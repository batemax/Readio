package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const feedColumns = `id, title, description, interval_minutes, max_items, token_hash, token_ciphertext, config_version, next_fetch_at, last_published_at, created_at, updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFeed(row rowScanner) (Feed, error) {
	var f Feed
	var lastPublished sql.NullInt64
	err := row.Scan(&f.ID, &f.Title, &f.Description, &f.IntervalMinutes, &f.MaxItems, &f.TokenHash,
		&f.TokenCiphertext, &f.ConfigVersion, &f.NextFetchAt, &lastPublished, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		return Feed{}, err
	}
	if lastPublished.Valid {
		f.LastPublishedAt = lastPublished.Int64
	}
	return f, nil
}

func scanSource(row rowScanner) (Source, error) {
	var src Source
	var attempt, success sql.NullInt64
	var errCode, etag, lastModified sql.NullString
	err := row.Scan(&src.ID, &src.FeedID, &src.URL, &src.URLHash, &src.Position, &src.Title, &src.Status,
		&attempt, &success, &errCode, &etag, &lastModified, &src.CreatedAt, &src.UpdatedAt)
	if err != nil {
		return Source{}, err
	}
	if attempt.Valid {
		src.LastAttemptAt = attempt.Int64
	}
	if success.Valid {
		src.LastSuccessAt = success.Int64
	}
	src.LastErrorCode = errCode.String
	src.ETag = etag.String
	src.LastModified = lastModified.String
	return src, nil
}

const sourceColumns = `id, feed_id, url, url_hash, position, title, status, last_attempt_at, last_success_at, last_error_code, etag, last_modified, created_at, updated_at`

const qualifiedFeedColumns = `f.id, f.title, f.description, f.interval_minutes, f.max_items, f.token_hash, f.token_ciphertext, f.config_version, f.next_fetch_at, f.last_published_at, f.created_at, f.updated_at`

func (s *Store) CreateFeed(ctx context.Context, p CreateFeedParams) (*FeedDetails, error) {
	if p.Now == 0 {
		p.Now = time.Now().UnixMilli()
	}
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := s.exec(ctx, tx, `INSERT INTO merge_feeds (`+feedColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.ID, p.Title, p.Description, p.IntervalMinutes, p.MaxItems, p.TokenHash, p.TokenCiphertext, 1, p.Now, nil, p.Now, p.Now)
		if err != nil {
			return fmt.Errorf("insert feed: %w", err)
		}
		for i, src := range p.Sources {
			if src.ID == "" {
				src.ID = uuid.NewString()
			}
			_, err := s.exec(ctx, tx, `INSERT INTO sources (id, feed_id, url, url_hash, position, title, status, created_at, updated_at) VALUES (?,?,?,?,?,?,'pending',?,?)`,
				src.ID, p.ID, src.URL, src.URLHash, i, "", p.Now, p.Now)
			if err != nil {
				return fmt.Errorf("insert source: %w", err)
			}
		}
		return s.insertJob(ctx, tx, p.JobID, p.ID, 1, "create", len(p.Sources), p.Now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetFeed(ctx, p.ID)
}

func (s *Store) UpdateFeed(ctx context.Context, p UpdateFeedParams) (*FeedDetails, error) {
	if p.Now == 0 {
		p.Now = time.Now().UnixMilli()
	}
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var current int64
		err := s.queryRow(ctx, tx, `SELECT config_version FROM merge_feeds WHERE id = ?`+s.lockClause(), p.ID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != p.ConfigVersion {
			return ErrStaleVersion
		}
		nextVersion := current + 1
		_, err = s.exec(ctx, tx, `UPDATE merge_feeds SET title=?, description=?, interval_minutes=?, max_items=?, config_version=?, next_fetch_at=?, updated_at=? WHERE id=?`,
			p.Title, p.Description, p.IntervalMinutes, p.MaxItems, nextVersion, p.Now, p.Now, p.ID)
		if err != nil {
			return err
		}

		type existingSource struct {
			id, url, hash string
		}
		existing := map[string]existingSource{}
		rows, err := s.query(ctx, tx, `SELECT id, url, url_hash FROM sources WHERE feed_id = ?`, p.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var e existingSource
			if err := rows.Scan(&e.id, &e.url, &e.hash); err != nil {
				rows.Close()
				return err
			}
			existing[e.id] = e
		}
		if err := rows.Close(); err != nil {
			return err
		}

		keep := map[string]bool{}
		for i, in := range p.Sources {
			if in.ID == "" {
				newID := uuid.NewString()
				_, err := s.exec(ctx, tx, `INSERT INTO sources (id, feed_id, url, url_hash, position, title, status, created_at, updated_at) VALUES (?,?,?,?,?,?,'pending',?,?)`,
					newID, p.ID, in.URL, in.URLHash, i, "", p.Now, p.Now)
				if err != nil {
					return fmt.Errorf("insert new source: %w", err)
				}
				continue
			}
			old, ok := existing[in.ID]
			if !ok {
				return fmt.Errorf("%w: source %s does not belong to feed", ErrConflict, in.ID)
			}
			if old.hash != in.URLHash {
				if _, err := s.exec(ctx, tx, `DELETE FROM sources WHERE id = ? AND feed_id = ?`, in.ID, p.ID); err != nil {
					return err
				}
				newID := uuid.NewString()
				_, err := s.exec(ctx, tx, `INSERT INTO sources (id, feed_id, url, url_hash, position, title, status, created_at, updated_at) VALUES (?,?,?,?,?,?,'pending',?,?)`,
					newID, p.ID, in.URL, in.URLHash, i, "", p.Now, p.Now)
				if err != nil {
					return fmt.Errorf("replace source: %w", err)
				}
				continue
			}
			keep[in.ID] = true
			if _, err := s.exec(ctx, tx, `UPDATE sources SET url=?, url_hash=?, position=?, updated_at=? WHERE id=? AND feed_id=?`,
				in.URL, in.URLHash, i, p.Now, in.ID, p.ID); err != nil {
				return err
			}
		}
		for id := range existing {
			if !keep[id] {
				if _, err := s.exec(ctx, tx, `DELETE FROM sources WHERE id = ? AND feed_id = ?`, id, p.ID); err != nil {
					return err
				}
			}
		}

		// Lowering max_items removes excess cached rows immediately; raising it
		// only fills up on later fetches.
		sourceRows, err := s.query(ctx, tx, `SELECT id FROM sources WHERE feed_id = ?`, p.ID)
		if err != nil {
			return err
		}
		var sourceIDs []string
		for sourceRows.Next() {
			var sourceID string
			if err := sourceRows.Scan(&sourceID); err != nil {
				_ = sourceRows.Close()
				return err
			}
			sourceIDs = append(sourceIDs, sourceID)
		}
		if err := sourceRows.Close(); err != nil {
			return err
		}
		for _, sourceID := range sourceIDs {
			if err := s.truncateSourceItems(ctx, tx, sourceID, p.MaxItems); err != nil {
				return err
			}
		}

		// A single active job per feed is enforced by a partial unique index.
		// When an old job exists it will notice the version change and enqueue
		// a fresh job itself; ON CONFLICT keeps this update idempotent.
		return s.insertJob(ctx, tx, p.JobID, p.ID, nextVersion, "config", len(p.Sources), p.Now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetFeed(ctx, p.ID)
}

func (s *Store) insertJob(ctx context.Context, tx Tx, id, feedID string, version int64, trigger string, total int, now int64) error {
	if id == "" {
		id = uuid.NewString()
	}
	_, err := s.exec(ctx, tx, `INSERT INTO refresh_jobs (id, feed_id, config_version, status, trigger_kind, requested_at, source_total) VALUES (?,?,?,'queued',?,?,?) ON CONFLICT DO NOTHING`,
		id, feedID, version, trigger, now, total)
	if err != nil {
		return fmt.Errorf("insert refresh job: %w", err)
	}
	return nil
}

func (s *Store) GetFeed(ctx context.Context, id string) (*FeedDetails, error) {
	feed, err := scanFeed(s.queryRow(ctx, s.db, `SELECT `+feedColumns+` FROM merge_feeds WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	details := &FeedDetails{Feed: feed}
	rows, err := s.query(ctx, s.db, `SELECT `+sourceColumns+` FROM sources WHERE feed_id = ? ORDER BY position, id`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		details.Sources = append(details.Sources, src)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if details.ActiveJob, err = s.getActiveJob(ctx, id); err != nil {
		return nil, err
	}
	if details.Snapshot, err = s.GetSnapshot(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if details.Snapshot != nil {
		details.PublishedConfigVersion = details.Snapshot.ConfigVersion
	}
	if status, err := s.latestJobStatus(ctx, id); err == nil {
		details.LastJobStatus = status
	}
	return details, nil
}

func (s *Store) GetFeedByTokenHash(ctx context.Context, hash string) (Feed, error) {
	feed, err := scanFeed(s.queryRow(ctx, s.db, `SELECT `+feedColumns+` FROM merge_feeds WHERE token_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return Feed{}, ErrNotFound
	}
	return feed, err
}

func (s *Store) DeleteFeed(ctx context.Context, id string) error {
	result, err := s.exec(ctx, s.db, `DELETE FROM merge_feeds WHERE id = ?`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ResetToken(ctx context.Context, id, tokenHash, tokenCiphertext string, now int64) error {
	result, err := s.exec(ctx, s.db, `UPDATE merge_feeds SET token_hash=?, token_ciphertext=?, updated_at=? WHERE id=?`,
		tokenHash, tokenCiphertext, now, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

type FeedCursor struct {
	CreatedAt int64
	ID        string
}

func (s *Store) ListFeeds(ctx context.Context, limit int, cursor *FeedCursor) ([]FeedSummary, bool, error) {
	if limit < 1 {
		limit = 20
	}
	query := `SELECT ` + qualifiedFeedColumns + `, s.generation, s.published_at, s.item_count, s.config_version AS published_config_version,
		(SELECT j.status FROM refresh_jobs j WHERE j.feed_id = f.id ORDER BY j.requested_at DESC, j.id DESC LIMIT 1)
		FROM merge_feeds f LEFT JOIN feed_snapshots s ON s.feed_id = f.id`
	var args []any
	if cursor != nil {
		query += ` WHERE (f.created_at < ? OR (f.created_at = ? AND f.id < ?))`
		args = append(args, cursor.CreatedAt, cursor.CreatedAt, cursor.ID)
	}
	query += ` ORDER BY f.created_at DESC, f.id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := s.query(ctx, s.db, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var result []FeedSummary
	for rows.Next() {
		var summary FeedSummary
		var lastPublished, publishedAt sql.NullInt64
		var generation sql.NullInt64
		var itemCount sql.NullInt64
		var publishedVersion sql.NullInt64
		var lastJob sql.NullString
		err := rows.Scan(&summary.ID, &summary.Title, &summary.Description, &summary.IntervalMinutes, &summary.MaxItems,
			&summary.TokenHash, &summary.TokenCiphertext, &summary.ConfigVersion, &summary.NextFetchAt, &lastPublished,
			&summary.CreatedAt, &summary.UpdatedAt, &generation, &publishedAt, &itemCount, &publishedVersion, &lastJob)
		if err != nil {
			return nil, false, err
		}
		if lastPublished.Valid {
			summary.LastPublishedAt = lastPublished.Int64
		}
		summary.SnapshotReady = generation.Valid
		summary.SnapshotGeneration = generation.Int64
		summary.PublishedAt = publishedAt.Int64
		summary.ItemCount = int(itemCount.Int64)
		summary.PublishedConfigVersion = publishedVersion.Int64
		summary.LastJobStatus = lastJob.String
		result = append(result, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(result) > limit
	if more {
		result = result[:limit]
	}
	return result, more, nil
}

func (s *Store) latestJobStatus(ctx context.Context, feedID string) (string, error) {
	var status sql.NullString
	err := s.queryRow(ctx, s.db, `SELECT status FROM refresh_jobs WHERE feed_id = ? ORDER BY requested_at DESC, id DESC LIMIT 1`, feedID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return status.String, err
}

func (s *Store) CountSources(ctx context.Context, feedID string) (int, error) {
	var count int
	err := s.queryRow(ctx, s.db, `SELECT COUNT(*) FROM sources WHERE feed_id = ?`, feedID).Scan(&count)
	return count, err
}

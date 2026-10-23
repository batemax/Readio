package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func (s *Store) Publish(ctx context.Context, p PublishParams) (*Snapshot, error) {
	var published Snapshot
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var currentVersion int64
		err := s.queryRow(ctx, tx, `SELECT config_version FROM merge_feeds WHERE id=?`+s.lockClause(), p.FeedID).Scan(&currentVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if currentVersion != p.ConfigVersion {
			return ErrStaleVersion
		}

		var generation int64
		err = s.queryRow(ctx, tx, `SELECT generation FROM feed_snapshots WHERE feed_id=?`+s.lockClause(), p.FeedID).Scan(&generation)
		if errors.Is(err, sql.ErrNoRows) {
			generation = 1
		} else if err != nil {
			return err
		} else {
			generation++
		}

		_, err = s.exec(ctx, tx, `INSERT INTO feed_snapshots (feed_id, generation, config_version, rss_xml, content_hash, item_count, published_at)
			VALUES (?,?,?,?,?,?,?)
			ON CONFLICT (feed_id) DO UPDATE SET generation=excluded.generation, config_version=excluded.config_version,
			rss_xml=excluded.rss_xml, content_hash=excluded.content_hash, item_count=excluded.item_count, published_at=excluded.published_at`,
			p.FeedID, generation, p.ConfigVersion, p.RSSXML, p.ContentHash, len(p.Items), p.PublishedAt)
		if err != nil {
			return fmt.Errorf("write snapshot: %w", err)
		}
		if _, err := s.exec(ctx, tx, `DELETE FROM feed_snapshot_items WHERE feed_id=?`, p.FeedID); err != nil {
			return err
		}
		for position, item := range p.Items {
			metadata := item.Podcast
			if metadata == nil {
				metadata = map[string]string{}
			}
			payload, err := json.Marshal(metadata)
			if err != nil {
				return err
			}
			enclosureURL, enclosureType, enclosureLength := any(nil), any(nil), any(nil)
			if item.EnclosureURL != "" {
				enclosureURL, enclosureType, enclosureLength = item.EnclosureURL, item.EnclosureType, item.EnclosureLength
			}
			_, err = s.exec(ctx, tx, `INSERT INTO feed_snapshot_items
				(feed_id, position, identity_key, title, summary_html, link, published_at, source_title, source_url,
				 enclosure_url, enclosure_type, enclosure_length, podcast_metadata)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				p.FeedID, position, item.IdentityKey, item.Title, item.SummaryHTML, nullableString(item.Link),
				item.PublishedAt, item.SourceTitle, item.SourceURL, enclosureURL, enclosureType, enclosureLength, string(payload))
			if err != nil {
				return fmt.Errorf("write snapshot item: %w", err)
			}
		}
		_, err = s.exec(ctx, tx, `UPDATE merge_feeds SET last_published_at=?, next_fetch_at=? WHERE id=?`, p.PublishedAt, p.NextFetchAt, p.FeedID)
		if err != nil {
			return err
		}
		_, err = s.exec(ctx, tx, `UPDATE refresh_jobs SET status=?, source_succeeded=?, source_failed=?, last_error_code=?, finished_at=? WHERE id=?`,
			p.JobStatus, p.Succeeded, p.Failed, nullableString(p.LastError), p.PublishedAt, p.JobID)
		if err != nil {
			return err
		}
		if err := s.cleanupJobs(ctx, tx, p.FeedID); err != nil {
			return err
		}
		published = Snapshot{
			FeedID: p.FeedID, Generation: generation, ConfigVersion: p.ConfigVersion,
			RSSXML: p.RSSXML, ContentHash: p.ContentHash, ItemCount: len(p.Items), PublishedAt: p.PublishedAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &published, nil
}

func (s *Store) GetSnapshot(ctx context.Context, feedID string) (*Snapshot, error) {
	var snapshot Snapshot
	err := s.queryRow(ctx, s.db, `SELECT feed_id, generation, config_version, rss_xml, content_hash, item_count, published_at
		FROM feed_snapshots WHERE feed_id=?`, feedID).Scan(&snapshot.FeedID, &snapshot.Generation, &snapshot.ConfigVersion,
		&snapshot.RSSXML, &snapshot.ContentHash, &snapshot.ItemCount, &snapshot.PublishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

// SnapshotItems returns preview rows after a position, bound to a generation.
func (s *Store) SnapshotItems(ctx context.Context, feedID string, generation int64, afterPosition int, limit int) (*SnapshotPage, error) {
	if limit < 1 {
		limit = 20
	}
	var current int64
	err := s.queryRow(ctx, s.db, `SELECT generation FROM feed_snapshots WHERE feed_id=?`, feedID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		if generation != 0 {
			return nil, ErrSnapshotChanged
		}
		return &SnapshotPage{}, nil
	}
	if err != nil {
		return nil, err
	}
	if current != generation {
		return nil, ErrSnapshotChanged
	}
	rows, err := s.query(ctx, s.db, `SELECT position, identity_key, title, summary_html, link, published_at, source_title, source_url,
		enclosure_url, enclosure_type, enclosure_length, podcast_metadata
		FROM feed_snapshot_items WHERE feed_id=? AND position >= ? ORDER BY position LIMIT ?`, feedID, afterPosition, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &SnapshotPage{Generation: generation}
	for rows.Next() {
		var item Item
		var position int
		var link, enclosureURL, enclosureType sql.NullString
		var enclosureLength sql.NullInt64
		var metadata string
		if err := rows.Scan(&position, &item.IdentityKey, &item.Title, &item.SummaryHTML, &link, &item.PublishedAt,
			&item.SourceTitle, &item.SourceURL, &enclosureURL, &enclosureType, &enclosureLength, &metadata); err != nil {
			return nil, err
		}
		item.ID = item.IdentityKey
		item.Link = link.String
		item.EnclosureURL = enclosureURL.String
		item.EnclosureType = enclosureType.String
		item.EnclosureLength = enclosureLength.Int64
		item.Podcast = decodeMetadata(metadata)
		item.SourcePosition = position
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.HasMore = true
		if len(page.Items) > 0 {
			page.NextCursor = page.Items[len(page.Items)-1].SourcePosition + 1
		}
	}
	return page, nil
}

func (s *Store) SnapshotGeneration(ctx context.Context, feedID string) (int64, bool, error) {
	var generation int64
	err := s.queryRow(ctx, s.db, `SELECT generation FROM feed_snapshots WHERE feed_id=?`, feedID).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return generation, true, nil
}

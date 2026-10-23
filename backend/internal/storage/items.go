package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

type CacheSourceParams struct {
	FeedID        string
	SourceID      string
	ConfigVersion int64
	SourceTitle   string
	ETag          string
	LastModified  string
	Items         []Item
	MaxItems      int
	Now           int64
}

// CacheSourceResult stores one successful source result. The source cache,
// conditional request markers and source status commit together.
func (s *Store) CacheSourceResult(ctx context.Context, p CacheSourceParams) (int, error) {
	if p.MaxItems < 1 {
		p.MaxItems = 500
	}
	cached := 0
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		version, err := s.lockFeedVersion(ctx, tx, p.FeedID)
		if errors.Is(err, ErrNotFound) {
			return ErrSourceGone
		}
		if err != nil {
			return err
		}
		if err := s.requireSource(ctx, tx, p.FeedID, p.SourceID); err != nil {
			return err
		}
		if version != p.ConfigVersion {
			return ErrStaleVersion
		}
		for _, item := range p.Items {
			metadata := item.Podcast
			if metadata == nil {
				metadata = map[string]string{}
			}
			payload, err := json.Marshal(metadata)
			if err != nil {
				return fmt.Errorf("encode podcast metadata: %w", err)
			}
			enclosureURL, enclosureType, enclosureLength := any(nil), any(nil), any(nil)
			if item.EnclosureURL != "" {
				enclosureURL, enclosureType, enclosureLength = item.EnclosureURL, item.EnclosureType, item.EnclosureLength
			}
			updatePublished := ""
			if item.PublishedExplicit {
				updatePublished = "published_at=excluded.published_at,"
			}
			_, err = s.exec(ctx, tx, `INSERT INTO source_items
				(id, source_id, identity_key, guid, link, title, summary_html, published_at, first_seen_at, enclosure_url, enclosure_type, enclosure_length, podcast_metadata, updated_at)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT (source_id, identity_key) DO UPDATE SET
					guid=excluded.guid, link=excluded.link, title=excluded.title, summary_html=excluded.summary_html,
					`+updatePublished+`
					enclosure_url=excluded.enclosure_url, enclosure_type=excluded.enclosure_type,
					enclosure_length=excluded.enclosure_length, podcast_metadata=excluded.podcast_metadata, updated_at=excluded.updated_at`,
				item.ID, p.SourceID, item.IdentityKey, nullableString(item.GUID), nullableString(item.Link), item.Title,
				item.SummaryHTML, item.PublishedAt, item.FirstSeenAt, enclosureURL, enclosureType, enclosureLength, string(payload), p.Now)
			if err != nil {
				return fmt.Errorf("upsert source item: %w", err)
			}
			cached++
		}
		_, err = s.exec(ctx, tx, `UPDATE sources SET title=?, status='ok', last_attempt_at=?, last_success_at=?,
			last_error_code=NULL, etag=?, last_modified=?, updated_at=? WHERE id=? AND feed_id=?`,
			p.SourceTitle, p.Now, p.Now, nullableString(p.ETag), nullableString(p.LastModified), p.Now, p.SourceID, p.FeedID)
		if err != nil {
			return err
		}
		return s.truncateSourceItems(ctx, tx, p.SourceID, p.MaxItems)
	})
	return cached, err
}

func (s *Store) truncateSourceItems(ctx context.Context, tx Tx, sourceID string, maxItems int) error {
	_, err := s.exec(ctx, tx, `DELETE FROM source_items WHERE source_id = ? AND identity_key NOT IN (
		SELECT identity_key FROM source_items WHERE source_id = ? ORDER BY published_at DESC, identity_key ASC LIMIT ?
	)`, sourceID, sourceID, maxItems)
	return err
}

func (s *Store) UpdateSourceNotModified(ctx context.Context, feedID, sourceID string, version int64, now int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := s.lockFeedVersion(ctx, tx, feedID)
		if errors.Is(err, ErrNotFound) {
			return ErrSourceGone
		}
		if err != nil {
			return err
		}
		if err := s.requireSource(ctx, tx, feedID, sourceID); err != nil {
			return err
		}
		if current != version {
			return ErrStaleVersion
		}
		_, err = s.exec(ctx, tx, `UPDATE sources SET status='ok', last_attempt_at=?, last_success_at=?, last_error_code=NULL, updated_at=?
			WHERE id=? AND feed_id=?`, now, now, now, sourceID, feedID)
		return err
	})
}

func (s *Store) UpdateSourceFailure(ctx context.Context, feedID, sourceID string, version int64, code string, now int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := s.lockFeedVersion(ctx, tx, feedID)
		if errors.Is(err, ErrNotFound) {
			return ErrSourceGone
		}
		if err != nil {
			return err
		}
		if err := s.requireSource(ctx, tx, feedID, sourceID); err != nil {
			return err
		}
		if current != version {
			return ErrStaleVersion
		}
		_, err = s.exec(ctx, tx, `UPDATE sources SET status='error', last_attempt_at=?, last_error_code=?, updated_at=?
			WHERE id=? AND feed_id=?`, now, code, now, sourceID, feedID)
		return err
	})
}

func (s *Store) LoadMergeItems(ctx context.Context, feedID string) ([]Item, error) {
	rows, err := s.query(ctx, s.db, `SELECT i.id, i.identity_key, i.guid, i.link, i.title, i.summary_html, i.published_at,
		i.first_seen_at, i.enclosure_url, i.enclosure_type, i.enclosure_length, i.podcast_metadata,
		s.title, s.url, s.position
		FROM source_items i JOIN sources s ON s.id = i.source_id
		WHERE s.feed_id = ? ORDER BY i.published_at DESC, i.identity_key ASC`, feedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Item
	for rows.Next() {
		var item Item
		var guid, link, enclosureURL, enclosureType sql.NullString
		var enclosureLength sql.NullInt64
		var metadata string
		if err := rows.Scan(&item.ID, &item.IdentityKey, &guid, &link, &item.Title, &item.SummaryHTML, &item.PublishedAt,
			&item.FirstSeenAt, &enclosureURL, &enclosureType, &enclosureLength, &metadata,
			&item.SourceTitle, &item.SourceURL, &item.SourcePosition); err != nil {
			return nil, err
		}
		item.GUID = guid.String
		item.Link = link.String
		item.EnclosureURL = enclosureURL.String
		item.EnclosureType = enclosureType.String
		item.EnclosureLength = enclosureLength.Int64
		item.Podcast = decodeMetadata(metadata)
		result = append(result, item)
	}
	return result, rows.Err()
}

func decodeMetadata(raw string) map[string]string {
	if raw == "" {
		return map[string]string{}
	}
	result := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return map[string]string{}
	}
	return result
}

func (s *Store) lockFeedVersion(ctx context.Context, tx Tx, feedID string) (int64, error) {
	var version int64
	err := s.queryRow(ctx, tx, `SELECT config_version FROM merge_feeds WHERE id = ?`+s.lockClause(), feedID).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return version, err
}

func (s *Store) requireSource(ctx context.Context, tx Tx, feedID, sourceID string) error {
	var one int
	err := s.queryRow(ctx, tx, `SELECT 1 FROM sources WHERE id = ? AND feed_id = ?`, sourceID, feedID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSourceGone
	}
	return err
}

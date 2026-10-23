package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const jobColumns = `id, feed_id, config_version, status, trigger_kind, requested_at, started_at, finished_at, source_total, source_succeeded, source_failed, last_error_code`

func scanJob(row rowScanner) (Job, error) {
	var j Job
	var started, finished sql.NullInt64
	var errCode sql.NullString
	err := row.Scan(&j.ID, &j.FeedID, &j.ConfigVersion, &j.Status, &j.TriggerKind, &j.RequestedAt,
		&started, &finished, &j.SourceTotal, &j.SourceSucceeded, &j.SourceFailed, &errCode)
	if err != nil {
		return Job{}, err
	}
	if started.Valid {
		j.StartedAt = started.Int64
	}
	if finished.Valid {
		j.FinishedAt = finished.Int64
	}
	j.LastErrorCode = errCode.String
	return j, nil
}

const jobSourceColumns = `job_id, source_id, status, http_status, error_code, item_count, started_at, finished_at`

func (s *Store) getJobSources(ctx context.Context, jobID string) ([]JobSource, error) {
	rows, err := s.query(ctx, s.db, `SELECT `+jobSourceColumns+` FROM refresh_job_sources WHERE job_id = ? ORDER BY source_id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []JobSource
	for rows.Next() {
		var src JobSource
		var httpStatus sql.NullInt64
		var errCode sql.NullString
		var started, finished sql.NullInt64
		if err := rows.Scan(&src.JobID, &src.SourceID, &src.Status, &httpStatus, &errCode, &src.ItemCount, &started, &finished); err != nil {
			return nil, err
		}
		src.HTTPStatus = int(httpStatus.Int64)
		src.ErrorCode = errCode.String
		src.StartedAt = started.Int64
		src.FinishedAt = finished.Int64
		result = append(result, src)
	}
	return result, rows.Err()
}

func (s *Store) GetJob(ctx context.Context, id string) (*Job, error) {
	job, err := scanJob(s.queryRow(ctx, s.db, `SELECT `+jobColumns+` FROM refresh_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Sources, err = s.getJobSources(ctx, id); err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *Store) getActiveJob(ctx context.Context, feedID string) (*Job, error) {
	job, err := scanJob(s.queryRow(ctx, s.db, `SELECT `+jobColumns+` FROM refresh_jobs WHERE feed_id = ? AND status IN ('queued','running') LIMIT 1`, feedID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if job.Sources, err = s.getJobSources(ctx, job.ID); err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *Store) GetActiveJob(ctx context.Context, feedID string) (*Job, error) {
	return s.getActiveJob(ctx, feedID)
}

// EnsureActiveJob returns the current queued/running job or creates one.
func (s *Store) EnsureActiveJob(ctx context.Context, feedID, trigger string, now int64) (*Job, error) {
	if now == 0 {
		now = time.Now().UnixMilli()
	}
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var version int64
		var total int
		err := s.queryRow(ctx, tx, `SELECT config_version, (SELECT COUNT(*) FROM sources WHERE feed_id = merge_feeds.id) FROM merge_feeds WHERE id = ?`+s.lockClause(), feedID).Scan(&version, &total)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if total == 0 {
			return fmt.Errorf("feed has no sources")
		}
		return s.insertJob(ctx, tx, "", feedID, version, trigger, total, now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetActiveJob(ctx, feedID)
}

func (s *Store) StartJob(ctx context.Context, id string, now int64) error {
	result, err := s.exec(ctx, s.db, `UPDATE refresh_jobs SET status='running', started_at=? WHERE id=? AND status='queued'`, now, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrConflict
	}
	return nil
}

func (s *Store) StartJobSource(ctx context.Context, jobID, sourceID string, now int64) error {
	_, err := s.exec(ctx, s.db, `INSERT INTO refresh_job_sources (job_id, source_id, status, item_count, started_at) VALUES (?,?,'running',0,?)
		ON CONFLICT (job_id, source_id) DO UPDATE SET status='running', started_at=excluded.started_at, finished_at=NULL, error_code=NULL, http_status=NULL`,
		jobID, sourceID, now)
	return err
}

func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Store) FinishJobSource(ctx context.Context, jobID, sourceID, status string, httpStatus int, errorCode string, items int, now int64) error {
	_, err := s.exec(ctx, s.db, `UPDATE refresh_job_sources SET status=?, http_status=?, error_code=?, item_count=?, finished_at=? WHERE job_id=? AND source_id=?`,
		status, nullableInt(httpStatus), nullableString(errorCode), items, now, jobID, sourceID)
	return err
}

func (s *Store) FinishJob(ctx context.Context, jobID, feedID, status string, succeeded, failed int, lastError string, now, nextFetchAt int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		// Keep the feed -> job lock order used by publish and config changes.
		_, err := s.exec(ctx, tx, `UPDATE merge_feeds SET next_fetch_at=? WHERE id=?`, nextFetchAt, feedID)
		if err != nil {
			return err
		}
		_, err = s.exec(ctx, tx, `UPDATE refresh_jobs SET status=?, source_succeeded=?, source_failed=?, last_error_code=?, finished_at=? WHERE id=?`,
			status, succeeded, failed, nullableString(lastError), now, jobID)
		if err != nil {
			return err
		}
		return s.cleanupJobs(ctx, tx, feedID)
	})
}

func (s *Store) cleanupJobs(ctx context.Context, tx Tx, feedID string) error {
	_, err := s.exec(ctx, tx, `DELETE FROM refresh_jobs WHERE feed_id = ?
		AND status NOT IN ('queued','running')
		AND id NOT IN (
			SELECT id FROM refresh_jobs WHERE feed_id = ? AND status NOT IN ('queued','running')
			ORDER BY requested_at DESC, id DESC LIMIT 100
		)`, feedID, feedID)
	return err
}

// InterruptJobAndRequeue records that a job can no longer publish and makes
// sure the current configuration has an active refresh job.
func (s *Store) InterruptJobAndRequeue(ctx context.Context, jobID, feedID, trigger string, now int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := s.exec(ctx, tx, `UPDATE refresh_jobs SET status='interrupted', finished_at=? WHERE id=? AND status IN ('queued','running')`, now, jobID)
		if err != nil {
			return err
		}
		_, err = s.exec(ctx, tx, `UPDATE refresh_job_sources SET status='interrupted', finished_at=? WHERE job_id=? AND status='running'`, now, jobID)
		if err != nil {
			return err
		}
		var version int64
		var total int
		err = s.queryRow(ctx, tx, `SELECT config_version, (SELECT COUNT(*) FROM sources WHERE feed_id = merge_feeds.id) FROM merge_feeds WHERE id = ?`+s.lockClause(), feedID).Scan(&version, &total)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if total == 0 {
			return nil
		}
		if err := s.insertJob(ctx, tx, "", feedID, version, trigger, total, now); err != nil {
			return err
		}
		_, err = s.exec(ctx, tx, `UPDATE merge_feeds SET next_fetch_at=? WHERE id=?`, now, feedID)
		return err
	})
}

// EnqueueDueJobs creates queued jobs for feeds whose next_fetch_at has passed.
func (s *Store) EnqueueDueJobs(ctx context.Context, now int64, limit int) (int, error) {
	if limit < 1 {
		limit = 100
	}
	created := 0
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		rows, err := s.query(ctx, tx, `SELECT f.id, f.config_version, (SELECT COUNT(*) FROM sources WHERE feed_id = f.id)
			FROM merge_feeds f
			WHERE f.next_fetch_at <= ?
			AND NOT EXISTS (SELECT 1 FROM refresh_jobs j WHERE j.feed_id = f.id AND j.status IN ('queued','running'))
			ORDER BY f.next_fetch_at, f.id LIMIT ?`, now, limit)
		if err != nil {
			return err
		}
		type dueFeed struct {
			id      string
			version int64
			total   int
		}
		var due []dueFeed
		for rows.Next() {
			var f dueFeed
			if err := rows.Scan(&f.id, &f.version, &f.total); err != nil {
				rows.Close()
				return err
			}
			due = append(due, f)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, f := range due {
			if f.total == 0 {
				continue
			}
			if err := s.insertJob(ctx, tx, "", f.id, f.version, "scheduled", f.total, now); err != nil {
				return err
			}
			created++
		}
		return nil
	})
	return created, err
}

// RecoverRunningJobs marks jobs left running by a previous process as
// interrupted and makes their feeds due immediately.
func (s *Store) RecoverRunningJobs(ctx context.Context, now int64) (int, error) {
	count := 0
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		rows, err := s.query(ctx, tx, `SELECT DISTINCT feed_id FROM refresh_jobs WHERE status = 'running'`)
		if err != nil {
			return err
		}
		var feeds []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			feeds = append(feeds, id)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		_, err = s.exec(ctx, tx, `UPDATE refresh_job_sources SET status='interrupted', finished_at=? WHERE status='running'`, now)
		if err != nil {
			return err
		}
		result, err := s.exec(ctx, tx, `UPDATE refresh_jobs SET status='interrupted', finished_at=? WHERE status='running'`, now)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err == nil {
			count = int(n)
		}
		for _, feedID := range feeds {
			if _, err := s.exec(ctx, tx, `UPDATE merge_feeds SET next_fetch_at=? WHERE id=?`, now, feedID); err != nil {
				return err
			}
		}
		return nil
	})
	return count, err
}

// ClaimQueuedJob atomically moves one queued job to running.
func (s *Store) ClaimQueuedJob(ctx context.Context, now int64) (*Job, error) {
	var job *Job
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		row := s.queryRow(ctx, tx, `SELECT `+jobColumns+` FROM refresh_jobs WHERE status='queued' ORDER BY requested_at, id LIMIT 1`+s.lockClause())
		j, err := scanJob(row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNothingDue
		}
		if err != nil {
			return err
		}
		result, err := s.exec(ctx, tx, `UPDATE refresh_jobs SET status='running', started_at=? WHERE id=? AND status='queued'`, now, j.ID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrConflict
		}
		j.Status = "running"
		j.StartedAt = now
		job = &j
		return nil
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

// SetNextFetch updates the schedule time for a feed.
func (s *Store) SetNextFetch(ctx context.Context, feedID string, next int64) error {
	_, err := s.exec(ctx, s.db, `UPDATE merge_feeds SET next_fetch_at=? WHERE id=?`, next, feedID)
	return err
}

// NextFetchAt recomputes a feed's next fetch time from its interval.
func (s *Store) NextFetchAt(ctx context.Context, feedID string, from int64) (int64, int64, error) {
	var interval int
	err := s.queryRow(ctx, s.db, `SELECT interval_minutes FROM merge_feeds WHERE id=?`, feedID).Scan(&interval)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if err != nil {
		return 0, 0, err
	}
	return from + int64(interval)*60000, int64(interval), nil
}

func NewJobID() string { return uuid.NewString() }

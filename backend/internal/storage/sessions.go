package storage

import (
	"context"
	"database/sql"
	"errors"
)

func (s *Store) ClearSessions(ctx context.Context) error {
	_, err := s.exec(ctx, s.db, `DELETE FROM sessions`)
	return err
}

func (s *Store) CreateSession(ctx context.Context, tokenHash string, now, expiresAt int64) error {
	_, err := s.exec(ctx, s.db, `INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?,?,?)`, tokenHash, now, expiresAt)
	return err
}

func (s *Store) SessionValid(ctx context.Context, tokenHash string, now int64) (bool, error) {
	var expires int64
	err := s.queryRow(ctx, s.db, `SELECT expires_at FROM sessions WHERE token_hash=?`, tokenHash).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if expires <= now {
		_, _ = s.exec(ctx, s.db, `DELETE FROM sessions WHERE token_hash=?`, tokenHash)
		return false, nil
	}
	return true, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.exec(ctx, s.db, `DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

func (s *Store) PurgeExpiredSessions(ctx context.Context, now int64) (int64, error) {
	result, err := s.exec(ctx, s.db, `DELETE FROM sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

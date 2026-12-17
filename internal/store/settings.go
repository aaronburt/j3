package store

import (
	"context"
	"database/sql"
	"errors"
)

type notFoundError struct{}

func (notFoundError) Error() string { return "not found" }

func (notFoundError) NotFound() bool { return true }

var ErrNotFound error = notFoundError{}

func (s *Store) SetSetting(ctx context.Context, key string, value []byte, encrypted bool) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value_blob, encrypted) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value_blob = excluded.value_blob, encrypted = excluded.encrypted, updated_at = CURRENT_TIMESTAMP`,
		key, value, encrypted)
	return err
}

func (s *Store) GetSetting(ctx context.Context, key string) (value []byte, encrypted bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value_blob, encrypted FROM settings WHERE key = ?`, key).Scan(&value, &encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

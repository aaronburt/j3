package store

import (
	"context"
	"database/sql"
	"errors"
)

// Device is a signed-in browser or app. Times are Unix seconds.
type Device struct {
	ID         string
	Name       string
	Method     string
	CreatedAt  int64
	LastSeenAt int64
	ExpiresAt  int64
}

// APIKey is a named bearer key. ExpiresAt and LastUsedAt are 0 when unset.
type APIKey struct {
	ID         string
	Name       string
	Scope      string
	Hash       []byte
	Hint       string
	CreatedAt  int64
	LastUsedAt int64
	ExpiresAt  int64
}

func (s *Store) AddDevice(ctx context.Context, d Device) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO auth_devices (id, name, method, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.Method, d.CreatedAt, d.LastSeenAt, d.ExpiresAt)
	return err
}

func (s *Store) GetDevice(ctx context.Context, id string) (Device, error) {
	var d Device
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, method, created_at, last_seen_at, expires_at FROM auth_devices WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.Method, &d.CreatedAt, &d.LastSeenAt, &d.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

// ListDevices drops devices that expired before now and returns the rest, most
// recently seen first.
func (s *Store) ListDevices(ctx context.Context, now int64) ([]Device, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auth_devices WHERE expires_at <= ?`, now); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, method, created_at, last_seen_at, expires_at FROM auth_devices ORDER BY last_seen_at DESC, created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Name, &d.Method, &d.CreatedAt, &d.LastSeenAt, &d.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) TouchDevice(ctx context.Context, id string, lastSeen, expires int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE auth_devices SET last_seen_at = ?, expires_at = ? WHERE id = ?`, lastSeen, expires, id)
	return err
}

func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	return s.deleteOne(ctx, `DELETE FROM auth_devices WHERE id = ?`, id)
}

// DeleteDevicesExcept signs out every device but keep, which may be empty.
func (s *Store) DeleteDevicesExcept(ctx context.Context, keep string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_devices WHERE id != ?`, keep)
	return err
}

func (s *Store) AddAPIKey(ctx context.Context, k APIKey) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO auth_api_keys (id, name, scope, hash, hint, created_at, last_used_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Name, k.Scope, k.Hash, k.Hint, k.CreatedAt, k.LastUsedAt, k.ExpiresAt)
	return err
}

const selectAPIKey = `SELECT id, name, scope, hash, hint, created_at, last_used_at, expires_at FROM auth_api_keys`

func scanAPIKey(row interface{ Scan(...any) error }) (APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.Name, &k.Scope, &k.Hash, &k.Hint, &k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return k, err
}

func (s *Store) GetAPIKey(ctx context.Context, id string) (APIKey, error) {
	return scanAPIKey(s.db.QueryRowContext(ctx, selectAPIKey+` WHERE id = ?`, id))
}

func (s *Store) APIKeyByHash(ctx context.Context, hash []byte) (APIKey, error) {
	return scanAPIKey(s.db.QueryRowContext(ctx, selectAPIKey+` WHERE hash = ?`, hash))
}

func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, selectAPIKey+` ORDER BY created_at, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// RotateAPIKey gives a key a new secret; the old one stops working at once.
func (s *Store) RotateAPIKey(ctx context.Context, k APIKey) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE auth_api_keys SET hash = ?, hint = ?, created_at = ?, last_used_at = 0, expires_at = ? WHERE id = ?`,
		k.Hash, k.Hint, k.CreatedAt, k.ExpiresAt, k.ID)
	return err
}

func (s *Store) TouchAPIKey(ctx context.Context, id string, used int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE auth_api_keys SET last_used_at = ? WHERE id = ?`, used, id)
	return err
}

func (s *Store) DeleteAPIKey(ctx context.Context, id string) error {
	return s.deleteOne(ctx, `DELETE FROM auth_api_keys WHERE id = ?`, id)
}

func (s *Store) DeleteAllAPIKeys(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_api_keys`)
	return err
}

func (s *Store) deleteOne(ctx context.Context, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

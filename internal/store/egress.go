package store

import (
	"context"
	"time"
)

type AuditEntry struct {
	ID        int64
	Source    string
	Domain    string
	Method    string
	Allowed   bool
	CreatedAt time.Time
}

type AllowEntry struct {
	Domain  string
	AddedBy string
}

func (s *Store) AllowEntries(ctx context.Context) ([]AllowEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain, added_by FROM egress_allowlist ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AllowEntry
	for rows.Next() {
		var e AllowEntry
		if err := rows.Scan(&e.Domain, &e.AddedBy); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AllowedDomains(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain FROM egress_allowlist ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) AddDomain(ctx context.Context, domain, addedBy string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO egress_allowlist (domain, added_by) VALUES (?, ?) ON CONFLICT(domain) DO UPDATE SET added_by = excluded.added_by`, domain, addedBy)
	return err
}

func (s *Store) RemoveDomain(ctx context.Context, domain string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM egress_allowlist WHERE domain = ?`, domain)
	return err
}

func (s *Store) SeedAllowlist(ctx context.Context, domains []string) error {
	var seeded int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key = 'allowlist_seeded'`).Scan(&seeded); err != nil {
		return err
	}
	if seeded > 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range domains {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO egress_allowlist (domain) VALUES (?)`, d); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value_blob) VALUES ('allowlist_seeded', x'31')`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LogEgress(ctx context.Context, source, domain, method string, allowed bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO egress_audit (source, domain, method, allowed) VALUES (?, ?, ?, ?)`, source, domain, method, allowed)
	return err
}

func (s *Store) RecentEgress(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, source, domain, method, allowed, created_at FROM egress_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.Source, &e.Domain, &e.Method, &e.Allowed, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

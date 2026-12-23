package store

import (
	"context"
	"time"
)

// NoticeQuestion is the kind of a goal's open question. Its text is read from
// the goal, so the notice goes once the question is answered.
const NoticeQuestion = "question"

type Notice struct {
	ID        int64
	Key       string
	Kind      string
	Title     string
	Question  string
	SessionID string
	CreatedAt time.Time
}

// AddNotice stores n in place of any earlier notice with the same key, and
// drops notices older than 30 days. The replacement gets a new id, so a
// dismissal of the earlier one cannot hide it.
func (s *Store) AddNotice(ctx context.Context, n Notice) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM notices WHERE key = ? OR created_at < datetime('now', '-30 days')`, n.Key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO notices (key, kind, title, session_id) VALUES (?, ?, ?, ?)`,
		n.Key, n.Kind, n.Title, n.SessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// NoticedToday reports whether key got a notice in the last 24 hours, even one
// that has been dismissed.
func (s *Store) NoticedToday(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notices WHERE key = ? AND created_at > datetime('now', '-1 day')`, key).Scan(&n)
	return n > 0, err
}

// Notices returns what has not been dismissed, newest first.
func (s *Store) Notices(ctx context.Context) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.id, n.key, n.kind, n.title, COALESCE(g.question, ''), n.session_id, n.created_at
		FROM notices n LEFT JOIN goals g ON n.kind = ?1 AND g.session_id = n.session_id
		WHERE n.dismissed = 0 AND (n.kind != ?1 OR COALESCE(g.question, '') != '')
		ORDER BY n.id DESC LIMIT 100`, NoticeQuestion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.Key, &n.Kind, &n.Title, &n.Question, &n.SessionID, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) DismissNotice(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE notices SET dismissed = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DismissNotices dismisses every notice up to and including id upTo, so one
// that arrived after the list was read stays.
func (s *Store) DismissNotices(ctx context.Context, upTo int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notices SET dismissed = 1 WHERE id <= ?`, upTo)
	return err
}

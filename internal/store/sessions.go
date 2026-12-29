package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

type Session struct {
	ID                string
	Title             string
	Provider          string
	Model             string
	WorkingDir        string
	CompactionSummary string
	CompactedBeforeID int64
	ParentID          string // owning chat for subagent sessions, else empty
	Goal              bool   // the chat a goal's check-ins run in, kept when the goal is deleted
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type Message struct {
	ID          int64
	SessionID   string
	Role        string
	Text        string
	PayloadJSON string
	ToolCallID  string
	TokensIn    int
	TokensOut   int
	CostUSD     float64
	CreatedAt   time.Time
}

type SearchHit struct {
	MessageID int64
	SessionID string
	Snippet   string
}

const sessionCols = `id, title, provider, model, working_dir, compaction_summary, compacted_before_id, parent_id, goal, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scanSession(r scanner) (Session, error) {
	var s Session
	err := r.Scan(&s.ID, &s.Title, &s.Provider, &s.Model, &s.WorkingDir, &s.CompactionSummary, &s.CompactedBeforeID, &s.ParentID, &s.Goal, &s.CreatedAt, &s.UpdatedAt)
	return s, err
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	if sess.WorkingDir == "" {
		sess.WorkingDir = "/workspace"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, title, provider, model, working_dir, parent_id, goal) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Title, sess.Provider, sess.Model, sess.WorkingDir, sess.ParentID, sess.Goal)
	return err
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id))
}

func (s *Store) ListSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions ORDER BY updated_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// LastUserText returns the user's newest message in the session, or "".
func (s *Store) LastUserText(ctx context.Context, sessionID string) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx,
		`SELECT content_text FROM messages WHERE session_id = ? AND role = 'user' ORDER BY id DESC LIMIT 1`, sessionID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}

func (s *Store) RenameSession(ctx context.Context, id, title string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET title = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, title, id)
	return err
}

func (s *Store) SetCompaction(ctx context.Context, id, summary string, beforeID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET compaction_summary = ?, compacted_before_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		summary, beforeID, id)
	return err
}

func (s *Store) UpdateSession(ctx context.Context, id string, title, provider, model *string) error {
	var titleArg, providerArg, modelArg any
	if title != nil {
		titleArg = *title
	}
	if provider != nil {
		providerArg = *provider
	}
	if model != nil {
		modelArg = *model
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET title = COALESCE(?, title), provider = COALESCE(?, provider), model = COALESCE(?, model), updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		titleArg, providerArg, modelArg, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := archiveActivity(ctx, tx, `se.id = ? OR se.parent_id = ?`, id, id); err != nil {
		return err
	}
	// Subagent sessions belong to their parent chat and go with it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE parent_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) AddMessage(ctx context.Context, m Message) (int64, error) {
	if m.PayloadJSON == "" {
		m.PayloadJSON = "{}"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var toolCallID any
	if m.ToolCallID != "" {
		toolCallID = m.ToolCallID
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO messages (session_id, role, content_text, payload_json, tool_call_id, tokens_in, tokens_out, cost_usd)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.SessionID, m.Role, m.Text, m.PayloadJSON, toolCallID, m.TokensIn, m.TokensOut, m.CostUSD)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at = CURRENT_TIMESTAMP WHERE id = ?`, m.SessionID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) Messages(ctx context.Context, sessionID string, afterID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, role, content_text, payload_json, COALESCE(tool_call_id, ''), tokens_in, tokens_out, cost_usd, created_at
		 FROM messages WHERE session_id = ? AND id > ? ORDER BY id`, sessionID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Text, &m.PayloadJSON, &m.ToolCallID, &m.TokensIn, &m.TokensOut, &m.CostUSD, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// HasToolResult reports whether the session holds the result of a call with
// this id. Some providers use the same id again in later turns.
func (s *Store) HasToolResult(ctx context.Context, sessionID, toolCallID string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE session_id = ? AND role = 'tool' AND tool_call_id = ?)`, sessionID, toolCallID).Scan(&found)
	return found, err
}

// LastUserMessage returns the newest user message with an id up to maxID.
func (s *Store) LastUserMessage(ctx context.Context, sessionID string, maxID int64) (Message, error) {
	var m Message
	err := s.db.QueryRowContext(ctx,
		`SELECT id, payload_json, created_at FROM messages WHERE session_id = ? AND role = 'user' AND id <= ? ORDER BY id DESC LIMIT 1`,
		sessionID, maxID).Scan(&m.ID, &m.PayloadJSON, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	return m, err
}

func (s *Store) SessionCost(ctx context.Context, sessionID string) (tokensIn, tokensOut int, costUSD float64, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0), COALESCE(SUM(cost_usd), 0) FROM messages WHERE session_id = ?`,
		sessionID).Scan(&tokensIn, &tokensOut, &costUSD)
	return
}

type SessionCostTotals struct {
	TokensIn  int
	TokensOut int
	CostUSD   float64
}

func (s *Store) SessionCosts(ctx context.Context) (map[string]SessionCostTotals, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT session_id, COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0), COALESCE(SUM(cost_usd), 0)
		 FROM messages GROUP BY session_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]SessionCostTotals{}
	for rows.Next() {
		var id string
		var t SessionCostTotals
		if err := rows.Scan(&id, &t.TokensIn, &t.TokensOut, &t.CostUSD); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

func (s *Store) SearchMessages(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT rowid, session_id, snippet(messages_fts, 0, '[', ']', '…', 12)
		 FROM messages_fts WHERE messages_fts MATCH ? ORDER BY bm25(messages_fts) LIMIT ?`, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.Snippet); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DeleteMessage removes one message from a session. Deleting an assistant
// message also removes the tool results answering its tool calls, so the
// history never holds a tool result without the call that produced it.
func (s *Store) DeleteMessage(ctx context.Context, sessionID string, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role, payload string
	err = tx.QueryRowContext(ctx, `SELECT role, payload_json FROM messages WHERE id = ? AND session_id = ?`, id, sessionID).Scan(&role, &payload)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if role == "assistant" {
		var p struct {
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		}
		if json.Unmarshal([]byte(payload), &p) == nil {
			// Some providers use a call id again in a later turn, so only the
			// results before the next assistant message are this one's.
			var next int64
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(id), ?) FROM messages WHERE session_id = ? AND role = 'assistant' AND id > ?`,
				int64(math.MaxInt64), sessionID, id).Scan(&next); err != nil {
				return err
			}
			const own = `session_id = ? AND role = 'tool' AND tool_call_id = ? AND id > ? AND id < ?`
			for _, c := range p.ToolCalls {
				if c.ID == "" {
					continue
				}
				if err := archiveActivity(ctx, tx, `m.id IN (SELECT id FROM messages WHERE `+own+`)`, sessionID, c.ID, id, next); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE `+own, sessionID, c.ID, id, next); err != nil {
					return err
				}
			}
		}
	}
	if err := archiveActivity(ctx, tx, `m.id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ? AND session_id = ?`, id, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

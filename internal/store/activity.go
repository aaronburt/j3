package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The activity page is derived from what is already recorded (tool calls in
// messages, the egress audit, cron sessions), so it adds no tables of its own.

// cronTitlePattern matches the title the scheduler gives its sessions.
const cronTitlePattern = "[cron] %"

const sqlTime = "2006-01-02 15:04:05"

// ActivityMessage is a message that records something Jammy did: an assistant
// message that called tools, or the prompt that started a scheduled run.
type ActivityMessage struct {
	ID          int64
	SessionID   string
	Title       string
	ParentTitle string
	Role        string
	Text        string // user prompts only, capped
	PayloadJSON string // assistant messages only
	CreatedAt   time.Time
}

// ActivityMessages returns activity messages with an id below beforeID, newest
// first. scheduledOnly keeps scheduled runs and the subagents they started.
func (s *Store) ActivityMessages(ctx context.Context, beforeID int64, limit int, scheduledOnly bool) ([]ActivityMessage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.id, m.session_id, se.title, COALESCE(p.title, ''), m.role,
		        CASE WHEN m.role = 'user' THEN substr(m.content_text, 1, 2000) ELSE '' END,
		        CASE WHEN m.role = 'assistant' THEN m.payload_json ELSE '' END,
		        m.created_at
		 FROM messages m
		 JOIN sessions se ON se.id = m.session_id
		 LEFT JOIN sessions p ON p.id = se.parent_id AND se.parent_id != ''
		 WHERE m.id < ?
		   AND ((m.role = 'assistant' AND json_type(m.payload_json, '$.tool_calls') = 'array')
		     OR (m.role = 'user' AND se.title LIKE ?))
		   AND (? = 0 OR se.title LIKE ? OR p.title LIKE ?)
		 ORDER BY m.id DESC LIMIT ?`,
		beforeID, cronTitlePattern, scheduledOnly, cronTitlePattern, cronTitlePattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityMessage
	for rows.Next() {
		var m ActivityMessage
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Title, &m.ParentTitle, &m.Role, &m.Text, &m.PayloadJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ToolResult returns the start and the end of the first result stored for a
// tool call after the message that made it. Providers may reuse call ids, so
// the search is bounded to later messages of the same session. ok is false
// while the call has no result yet.
func (s *Store) ToolResult(ctx context.Context, sessionID, toolCallID string, afterID int64, maxRunes int) (head, tail string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT substr(content_text, 1, ?), substr(content_text, -40) FROM messages
		 WHERE session_id = ? AND id > ? AND role = 'tool' AND tool_call_id = ?
		 ORDER BY id LIMIT 1`,
		maxRunes, sessionID, afterID, toolCallID).Scan(&head, &tail)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return head, tail, true, nil
}

// EgressBefore returns audit entries with an id below beforeID, newest first.
func (s *Store) EgressBefore(ctx context.Context, beforeID int64, limit int, blockedOnly bool) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, source, domain, method, allowed, created_at FROM egress_audit
		 WHERE id < ? AND (? = 0 OR allowed = 0) ORDER BY id DESC LIMIT ?`, beforeID, blockedOnly, limit)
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

// ActivityStats totals what happened since a point in time.
type ActivityStats struct {
	Actions       int
	Problems      int // denied or errored tool calls
	ScheduledRuns int
	Blocked       int // blocked network requests
	CostUSD       float64
}

func (s *Store) ActivitySince(ctx context.Context, since time.Time) (ActivityStats, error) {
	var st ActivityStats
	at := since.UTC().Format(sqlTime)
	err := s.db.QueryRowContext(ctx,
		`SELECT
		   COALESCE(SUM(CASE WHEN role = 'assistant' AND json_type(payload_json, '$.tool_calls') = 'array'
		                     THEN json_array_length(payload_json, '$.tool_calls') ELSE 0 END), 0),
		   COALESCE(SUM(role = 'tool' AND (content_text LIKE 'Denied by %' OR content_text LIKE 'Denied: %' OR content_text LIKE 'error: %')), 0),
		   COALESCE(SUM(cost_usd), 0)
		 FROM messages WHERE created_at >= ?`, at).Scan(&st.Actions, &st.Problems, &st.CostUSD)
	if err != nil {
		return st, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions WHERE title LIKE ? AND created_at >= ?`, cronTitlePattern, at).Scan(&st.ScheduledRuns); err != nil {
		return st, err
	}
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM egress_audit WHERE allowed = 0 AND created_at >= ?`, at).Scan(&st.Blocked)
	return st, err
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The activity page is derived from what is already recorded: tool calls in
// messages, the egress audit and cron sessions. Deleting a chat or a message
// first copies what the page needs into activity_log, so the history of what
// Jammy did outlives the conversation.

// cronTitlePattern matches the title the scheduler gives its sessions.
const cronTitlePattern = "[cron] %"

const sqlTime = "2006-01-02 15:04:05"

// ActivityTextMax is how much of a tool result or run prompt the feed shows,
// and so how much activity_log keeps.
const ActivityTextMax = 4000

// archiveActivity copies what the activity page needs from the messages matched
// by where (a condition on messages m) into activity_log. Call it in the same
// transaction as the delete, before it.
func archiveActivity(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	const hasCalls = `CASE WHEN m.role = 'assistant' AND json_valid(m.payload_json)
		THEN COALESCE(json_type(m.payload_json, '$.tool_calls') = 'array', 0) ELSE 0 END`
	// A long tool result keeps its start, and its end for the exit status. Cost
	// rows without tool calls keep the spend total right.
	query := `INSERT OR IGNORE INTO activity_log
		(id, session_id, title, parent_title, role, content_text, payload_json, tool_call_id, cost_usd, created_at)
		SELECT m.id, m.session_id, se.title, COALESCE(p.title, ''), m.role,
		       CASE
		         WHEN m.role = 'user' AND se.title LIKE ? THEN substr(m.content_text, 1, ?)
		         WHEN m.role = 'tool' AND length(m.content_text) > ? + 40
		           THEN substr(m.content_text, 1, ?) || substr(m.content_text, -40)
		         WHEN m.role = 'tool' THEN m.content_text
		         ELSE '' END,
		       CASE WHEN ` + hasCalls + `
		         THEN json_object('tool_calls', json_extract(m.payload_json, '$.tool_calls')) ELSE '{}' END,
		       m.tool_call_id, m.cost_usd, m.created_at
		FROM messages m
		JOIN sessions se ON se.id = m.session_id
		LEFT JOIN sessions p ON p.id = se.parent_id AND se.parent_id != ''
		WHERE (` + where + `)
		  AND (m.role = 'tool' OR m.cost_usd > 0 OR ` + hasCalls + ` OR (m.role = 'user' AND se.title LIKE ?))`
	params := []any{cronTitlePattern, ActivityTextMax, ActivityTextMax, ActivityTextMax}
	params = append(params, args...)
	params = append(params, cronTitlePattern)
	_, err := tx.ExecContext(ctx, query, params...)
	return err
}

// ActivityMessage is a message that records something Jammy did: an assistant
// message that called tools, or the prompt that started a scheduled run.
type ActivityMessage struct {
	ID          int64
	SessionID   string
	Title       string
	ParentTitle string
	ChatDeleted bool
	Role        string
	Text        string // user prompts only, capped
	PayloadJSON string // assistant messages only
	CreatedAt   time.Time
}

// ActivityMessages returns activity messages with an id below beforeID, newest
// first, whether or not their chat still exists. scheduledOnly keeps scheduled
// runs and the subagents they started.
func (s *Store) ActivityMessages(ctx context.Context, beforeID int64, limit int, scheduledOnly bool) ([]ActivityMessage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.id, m.session_id, se.title, COALESCE(p.title, ''), 0, m.role,
		        CASE WHEN m.role = 'user' THEN substr(m.content_text, 1, ?1) ELSE '' END,
		        CASE WHEN m.role = 'assistant' THEN m.payload_json ELSE '' END,
		        m.created_at
		 FROM messages m
		 JOIN sessions se ON se.id = m.session_id
		 LEFT JOIN sessions p ON p.id = se.parent_id AND se.parent_id != ''
		 WHERE m.id < ?2
		   AND ((m.role = 'assistant' AND json_type(m.payload_json, '$.tool_calls') = 'array')
		     OR (m.role = 'user' AND se.title LIKE ?3))
		   AND (?4 = 0 OR se.title LIKE ?3 OR p.title LIKE ?3)
		 UNION ALL
		 SELECT l.id, l.session_id, l.title, l.parent_title,
		        NOT EXISTS (SELECT 1 FROM sessions se WHERE se.id = l.session_id), l.role,
		        CASE WHEN l.role = 'user' THEN l.content_text ELSE '' END,
		        CASE WHEN l.role = 'assistant' THEN l.payload_json ELSE '' END,
		        l.created_at
		 FROM activity_log l
		 WHERE l.id < ?2
		   AND ((l.role = 'assistant' AND json_type(l.payload_json, '$.tool_calls') = 'array')
		     OR (l.role = 'user' AND l.title LIKE ?3))
		   AND (?4 = 0 OR l.title LIKE ?3 OR l.parent_title LIKE ?3)
		 ORDER BY 1 DESC LIMIT ?5`,
		ActivityTextMax, beforeID, cronTitlePattern, scheduledOnly, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityMessage
	for rows.Next() {
		var m ActivityMessage
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Title, &m.ParentTitle, &m.ChatDeleted, &m.Role, &m.Text, &m.PayloadJSON, &m.CreatedAt); err != nil {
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
		`SELECT substr(content_text, 1, ?1), substr(content_text, -40) FROM (
		   SELECT id, content_text FROM messages
		   WHERE session_id = ?2 AND id > ?3 AND role = 'tool' AND tool_call_id = ?4
		   UNION ALL
		   SELECT id, content_text FROM activity_log
		   WHERE session_id = ?2 AND id > ?3 AND role = 'tool' AND tool_call_id = ?4
		 ) ORDER BY id LIMIT 1`,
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
		 FROM (
		   SELECT role, content_text, payload_json, cost_usd FROM messages WHERE created_at >= ?1
		   UNION ALL
		   SELECT role, content_text, payload_json, cost_usd FROM activity_log WHERE created_at >= ?1
		 )`, at).Scan(&st.Actions, &st.Problems, &st.CostUSD)
	if err != nil {
		return st, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM sessions WHERE title LIKE ?1 AND created_at >= ?2)
		      + (SELECT COUNT(DISTINCT session_id) FROM activity_log
		         WHERE role = 'user' AND title LIKE ?1 AND created_at >= ?2
		           AND session_id NOT IN (SELECT id FROM sessions))`, cronTitlePattern, at).Scan(&st.ScheduledRuns); err != nil {
		return st, err
	}
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM egress_audit WHERE allowed = 0 AND created_at >= ?`, at).Scan(&st.Blocked)
	return st, err
}

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/store"
)

const (
	activityDefaultLimit = 50
	activityMaxLimit     = 200
	// activityBatch and activityMaxBatches bound the work of one request when
	// a filter skips most rows; the cursor lets the client carry on.
	activityBatch      = 100
	activityMaxBatches = 20
	activitySummaryMax = 200
	activityDetailMax  = store.ActivityTextMax
)

type activityEntryJSON struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"` // tool, run or network
	CreatedAt time.Time `json:"created_at"`
	SessionID string    `json:"session_id,omitempty"`
	Session   string    `json:"session,omitempty"`
	Scheduled bool      `json:"scheduled,omitempty"`
	// ChatDeleted marks history kept from a chat that no longer exists.
	ChatDeleted bool   `json:"chat_deleted,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Summary     string `json:"summary"`
	Arguments   string `json:"arguments,omitempty"`
	Result      string `json:"result,omitempty"`
	Status      string `json:"status"` // ok, failed, denied, cancelled, pending, started, allowed or blocked
	Source      string `json:"source,omitempty"`
}

type activityStatsJSON struct {
	Actions       int     `json:"actions"`
	Problems      int     `json:"problems"`
	ScheduledRuns int     `json:"scheduled_runs"`
	Blocked       int     `json:"blocked"`
	CostUSD       float64 `json:"cost_usd"`
}

type activityPageJSON struct {
	Entries []activityEntryJSON `json:"entries"`
	Next    string              `json:"next,omitempty"`
	// Last24h is sent with the first page only.
	Last24h *activityStatsJSON `json:"last_24h,omitempty"`
}

// activity serves a single newest-first feed of what Jammy did: tool calls,
// scheduled runs and network requests.
func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	switch kind {
	case "":
		kind = "all"
	case "all", "actions", "scheduled", "problems", "network":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid kind"})
		return
	}
	limit := activityDefaultLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		limit = min(n, activityMaxLimit)
	}
	before := q.Get("before")
	feed, err := newActivityFeed(s.Store, kind, before)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	entries, next, err := feed.page(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := activityPageJSON{Entries: entries, Next: next}
	if before == "" {
		st, err := s.Store.ActivitySince(r.Context(), time.Now().Add(-24*time.Hour))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out.Last24h = &activityStatsJSON{st.Actions, st.Problems, st.ScheduledRuns, st.Blocked, st.CostUSD}
	}
	writeJSON(w, http.StatusOK, out)
}

// activitySource is one id-ordered stream being merged into the feed.
type activitySource[T any] struct {
	before int64 // cursor: only ids below this are still unread; 0 once exhausted
	buf    []T
	more   bool // the store may hold rows beyond buf
}

type activityFeed struct {
	st   *store.Store
	kind string
	msgs activitySource[store.ActivityMessage]
	net  activitySource[store.AuditEntry]
}

// newActivityFeed parses a cursor of the form "<message id>.<audit id>".
func newActivityFeed(st *store.Store, kind, cursor string) (*activityFeed, error) {
	msgBefore, netBefore := int64(math.MaxInt64), int64(math.MaxInt64)
	if cursor != "" {
		a, b, ok := strings.Cut(cursor, ".")
		var errA, errB error
		msgBefore, errA = strconv.ParseInt(a, 10, 64)
		netBefore, errB = strconv.ParseInt(b, 10, 64)
		if !ok || errA != nil || errB != nil || msgBefore < 0 || netBefore < 0 {
			return nil, fmt.Errorf("invalid cursor")
		}
	}
	switch kind {
	case "actions", "scheduled":
		netBefore = 0
	case "network":
		msgBefore = 0
	}
	return &activityFeed{
		st:   st,
		kind: kind,
		msgs: activitySource[store.ActivityMessage]{before: msgBefore, more: msgBefore > 0},
		net:  activitySource[store.AuditEntry]{before: netBefore, more: netBefore > 0},
	}, nil
}

func (f *activityFeed) page(ctx context.Context, limit int) ([]activityEntryJSON, string, error) {
	out := []activityEntryJSON{}
	batches := 0
	for len(out) < limit {
		if len(f.msgs.buf) == 0 && f.msgs.more {
			if batches == activityMaxBatches {
				break
			}
			batches++
			rows, err := f.st.ActivityMessages(ctx, f.msgs.before, activityBatch, f.kind == "scheduled")
			if err != nil {
				return nil, "", err
			}
			f.msgs.buf, f.msgs.more = rows, len(rows) == activityBatch
			if len(rows) == 0 {
				f.msgs.before = 0
			}
		}
		if len(f.net.buf) == 0 && f.net.more {
			rows, err := f.st.EgressBefore(ctx, f.net.before, activityBatch, f.kind == "problems")
			if err != nil {
				return nil, "", err
			}
			f.net.buf, f.net.more = rows, len(rows) == activityBatch
			if len(rows) == 0 {
				f.net.before = 0
			}
		}
		if len(f.msgs.buf) == 0 && len(f.net.buf) == 0 {
			break
		}
		if len(f.msgs.buf) > 0 && (len(f.net.buf) == 0 || !f.msgs.buf[0].CreatedAt.Before(f.net.buf[0].CreatedAt)) {
			m := f.msgs.buf[0]
			f.msgs.buf = f.msgs.buf[1:]
			// A message is never split across pages, so a page can run a
			// few entries past limit.
			entries, err := f.fromMessage(ctx, m)
			if err != nil {
				return nil, "", err
			}
			out = append(out, entries...)
			f.msgs.before = m.ID
			if len(f.msgs.buf) == 0 && !f.msgs.more {
				f.msgs.before = 0
			}
			continue
		}
		e := f.net.buf[0]
		f.net.buf = f.net.buf[1:]
		out = append(out, networkEntry(e))
		f.net.before = e.ID
		if len(f.net.buf) == 0 && !f.net.more {
			f.net.before = 0
		}
	}
	next := ""
	if f.msgs.before > 0 || f.net.before > 0 {
		next = strconv.FormatInt(f.msgs.before, 10) + "." + strconv.FormatInt(f.net.before, 10)
	}
	return out, next, nil
}

func networkEntry(e store.AuditEntry) activityEntryJSON {
	status := "allowed"
	if !e.Allowed {
		status = "blocked"
	}
	source := e.Source
	if source == "" {
		source = "workspace"
	}
	return activityEntryJSON{
		ID:        "n" + strconv.FormatInt(e.ID, 10),
		Type:      "network",
		CreatedAt: e.CreatedAt,
		Summary:   clip(e.Method+" "+e.Domain, activitySummaryMax),
		Status:    status,
		Source:    source,
	}
}

// fromMessage turns one stored message into feed entries, newest call first.
func (f *activityFeed) fromMessage(ctx context.Context, m store.ActivityMessage) ([]activityEntryJSON, error) {
	base := activityEntryJSON{
		ID:          "m" + strconv.FormatInt(m.ID, 10),
		CreatedAt:   m.CreatedAt,
		SessionID:   m.SessionID,
		Session:     m.Title,
		Scheduled:   isCronTitle(m.Title) || isCronTitle(m.ParentTitle),
		ChatDeleted: m.ChatDeleted,
	}
	if m.Role == "user" {
		if f.kind == "problems" {
			return nil, nil
		}
		base.Type, base.Status = "run", "started"
		base.Summary = clip(oneLine(m.Text), activitySummaryMax)
		base.Arguments = clip(m.Text, activityDetailMax)
		return []activityEntryJSON{base}, nil
	}
	var payload struct {
		ToolCalls []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal([]byte(m.PayloadJSON), &payload) != nil {
		return nil, nil // an unreadable row must not take the whole page down
	}
	var out []activityEntryJSON
	for i := len(payload.ToolCalls) - 1; i >= 0; i-- {
		call := payload.ToolCalls[i]
		head, tail, done, err := f.st.ToolResult(ctx, m.SessionID, call.ID, m.ID, activityDetailMax)
		if err != nil {
			return nil, err
		}
		status := toolStatus(call.Function.Name, head, tail, done)
		if f.kind == "problems" && status != "failed" && status != "denied" {
			continue
		}
		e := base
		e.ID += "." + strconv.Itoa(i)
		e.Type = "tool"
		e.Tool = call.Function.Name
		e.Summary = toolSummary(call.Function.Arguments)
		e.Arguments = clip(call.Function.Arguments, activityDetailMax)
		e.Result = head
		e.Status = status
		out = append(out, e)
	}
	return out, nil
}

func isCronTitle(title string) bool { return strings.HasPrefix(title, "[cron] ") }

var exitSuffix = regexp.MustCompile(`\[exit (-?\d+)\]\s*$`)

// toolStatus reads the outcome from the fixed wording the agent stores.
func toolStatus(tool, head, tail string, done bool) string {
	switch {
	case !done:
		return "pending"
	case head == "Cancelled":
		return "cancelled"
	case strings.HasPrefix(head, "Denied by ") || strings.HasPrefix(head, "Denied: "):
		return "denied"
	case strings.HasPrefix(head, "error: "):
		return "failed"
	}
	if tool == "shell_exec" || tool == "ssh_exec" {
		if m := exitSuffix.FindStringSubmatch(tail); m != nil && m[1] != "0" {
			return "failed"
		}
	}
	return "ok"
}

// summaryKeys are the arguments that best say what a call did, in order.
var summaryKeys = []string{"command", "url", "path", "query", "pattern", "name", "text", "new_text", "uri", "tasks"}

// toolSummary is a one-line description of a call's arguments.
func toolSummary(arguments string) string {
	var args map[string]any
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return clip(oneLine(arguments), activitySummaryMax)
	}
	for _, key := range summaryKeys {
		var text string
		switch v := args[key].(type) {
		case string:
			text = v
		case []any:
			var parts []string
			for _, item := range v {
				if s, ok := item.(string); ok {
					parts = append(parts, s)
				}
			}
			text = strings.Join(parts, "; ")
		}
		if text == "" {
			continue
		}
		if host, ok := args["host"].(string); ok && key == "command" {
			text = host + "$ " + text
		}
		if method, ok := args["method"].(string); ok && key == "url" {
			text = method + " " + text
		}
		return clip(oneLine(text), activitySummaryMax)
	}
	if len(args) == 0 {
		return ""
	}
	if ref, ok := args["ref"].(float64); ok && len(args) == 1 {
		return "element " + strconv.Itoa(int(ref))
	}
	if fields, ok := args["fields"].([]any); ok {
		var typed []string
		for _, field := range fields {
			if f, ok := field.(map[string]any); ok {
				if value, ok := f["value"].(string); ok {
					typed = append(typed, value)
				}
			}
		}
		if len(typed) > 0 {
			return clip(oneLine(strings.Join(typed, "; ")), activitySummaryMax)
		}
	}
	return clip(oneLine(arguments), activitySummaryMax)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip shortens s to at most n bytes without splitting a rune.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

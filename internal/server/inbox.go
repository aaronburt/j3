package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/agent"
)

// approvalInbox holds the calls scheduled runs are waiting on the user for.
// Approvals made in a chat stay in the chat: they end with its connection.
type approvalInbox struct {
	mu    sync.Mutex
	items []inboxItem
}

type inboxItem struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Title     string    `json:"title"`
	Tool      string    `json:"tool"`
	Preview   string    `json:"preview"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (b *approvalInbox) add(item inboxItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = append(b.items, item)
}

func (b *approvalInbox) remove(match func(inboxItem) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = slices.DeleteFunc(b.items, match)
}

func (b *approvalInbox) list() []inboxItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]inboxItem{}, b.items...)
}

func (s *Server) listApprovals(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.inbox.list())
}

func (s *Server) replyApproval(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Approve *bool `json:"approve"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil || req.Approve == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "approve must be true or false"})
		return
	}
	id := r.PathValue("id")
	listed := slices.ContainsFunc(s.inbox.list(), func(i inboxItem) bool { return i.ID == id })
	if !listed || s.Agent == nil || s.Agent.Approvals == nil || !s.Agent.Approvals.Reply(id, *req.Approve) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "that request is no longer waiting"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) publish(e agent.Event) {
	if s.Hub != nil {
		s.Hub.Publish(e)
	}
}

// RunScheduled runs a job as a live turn: open chats stream it, Stop cancels
// it and its approval requests wait in the inbox.
func (s *Server) RunScheduled(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
	handle, err := s.BeginScheduled(sessionID)
	if err != nil {
		return err
	}
	return s.RunScheduledTurn(ctx, handle, sessionID, prompt, maxSteps, emit)
}

// BeginScheduled claims a chat for a scheduled run. It fails with
// ErrTurnAlreadyRunning while the chat is busy.
func (s *Server) BeginScheduled(sessionID string) (*agent.TurnHandle, error) {
	if s.Agent == nil {
		return nil, errors.New("agent is not available")
	}
	return s.Agent.BeginTurn(sessionID)
}

// RunScheduledTurn is RunScheduled for a chat claimed with BeginScheduled.
func (s *Server) RunScheduledTurn(ctx context.Context, handle *agent.TurnHandle, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	title := "Scheduled job"
	if sess, err := s.Store.GetSession(ctx, sessionID); err == nil {
		title = strings.TrimPrefix(sess.Title, "[cron] ")
	}
	turn := s.live.begin(sessionID, cancel)
	s.publish(agent.Event{Type: "turn_started", SessionID: sessionID})
	defer func() {
		s.inbox.remove(func(i inboxItem) bool { return i.SessionID == sessionID })
		s.live.endTurn(sessionID, turn)
		s.publish(agent.Event{Type: "approvals_changed"})
	}()
	err := s.Agent.RunUnattendedTurn(ctx, handle, prompt, maxSteps, func(e agent.Event) {
		s.live.observe(e)
		switch e.Type {
		case "approval_required":
			s.inbox.add(inboxItem{ID: e.ToolCallID, SessionID: sessionID, Title: title, Tool: e.Name, Preview: e.Text, Reason: e.Reason, CreatedAt: time.Now().UTC()})
			s.publish(agent.Event{Type: "approvals_changed"})
			// No arguments: a notification may pass through a public server.
			s.notify("Jammy needs approval", title+" wants to use "+e.Name, "approvals")
		case "approval_resolved":
			s.inbox.remove(func(i inboxItem) bool { return i.ID == e.ToolCallID })
			s.publish(agent.Event{Type: "approvals_changed"})
		}
		s.publish(e)
		emit(e)
	})
	if err != nil {
		s.publish(agent.Event{Type: "turn_done", SessionID: sessionID})
	}
	return err
}

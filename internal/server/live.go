package server

import (
	"context"
	"sync"

	"github.com/aaronburt/j3/internal/agent"
)

// maxLivePartial caps the in-flight assistant text kept for devices that open
// a session while a turn is already streaming.
const maxLivePartial = 256 << 10

type liveTurn struct {
	cancel    context.CancelFunc
	partial   []byte
	approvals map[string]agent.Event
}

// liveRegistry tracks the turns that are running right now, across every
// connection, so a second device can join one mid-stream and cancel it.
type liveRegistry struct {
	mu    sync.Mutex
	turns map[string]*liveTurn
}

func (r *liveRegistry) begin(sessionID string, cancel context.CancelFunc) *liveTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.turns == nil {
		r.turns = map[string]*liveTurn{}
	}
	t := &liveTurn{cancel: cancel, approvals: map[string]agent.Event{}}
	r.turns[sessionID] = t
	return t
}

// endTurn drops t unless a newer turn has already taken its place.
func (r *liveRegistry) endTurn(sessionID string, t *liveTurn) {
	r.mu.Lock()
	if r.turns[sessionID] == t {
		delete(r.turns, sessionID)
	}
	r.mu.Unlock()
}

func (r *liveRegistry) end(sessionID string) {
	r.mu.Lock()
	delete(r.turns, sessionID)
	r.mu.Unlock()
}

func (r *liveRegistry) running(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turns[sessionID] != nil
}

func (r *liveRegistry) cancel(sessionID string) {
	r.mu.Lock()
	t := r.turns[sessionID]
	r.mu.Unlock()
	if t != nil {
		t.cancel()
	}
}

// observe folds a turn event into the session's replayable state: the text of
// the assistant message still streaming and any approvals awaiting an answer.
func (r *liveRegistry) observe(e agent.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.turns[e.SessionID]
	if t == nil {
		return
	}
	switch e.Type {
	case "token_delta":
		if len(t.partial)+len(e.Text) <= maxLivePartial {
			t.partial = append(t.partial, e.Text...)
		}
	case "cost_update", "steer_applied":
		// The streamed text is persisted by now; history already holds it.
		t.partial = t.partial[:0]
	case "approval_required":
		t.approvals[e.ToolCallID] = e
	case "approval_resolved", "tool_output", "tool_end":
		delete(t.approvals, e.ToolCallID)
	}
}

// snapshot returns the events that bring a newly attached device up to date
// with the session's running turn, or nil when no turn is running.
func (r *liveRegistry) snapshot(sessionID string) []agent.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.turns[sessionID]
	if t == nil {
		return nil
	}
	out := []agent.Event{{Type: "turn_started", SessionID: sessionID}}
	if len(t.partial) > 0 {
		out = append(out, agent.Event{Type: "token_delta", SessionID: sessionID, Text: string(t.partial)})
	}
	for _, e := range t.approvals {
		out = append(out, e)
	}
	return out
}

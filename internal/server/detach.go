package server

import (
	"context"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/store"
)

// A chat turn keeps running when the connection that started it closes: a
// phone drops its socket as soon as the app is put away. A device that opens
// the chat again picks the turn up with session_watch.

// detachedTurnLimit bounds a turn after its connection has gone, including any
// time it waits in the approval inbox.
const detachedTurnLimit = 24 * time.Hour

// Notifications may pass through a public server, so these name the tool only:
// chat titles come from what the user typed.

func (s *Server) detachTurn(sessionID string, cancel context.CancelFunc, done <-chan struct{}) {
	go func() {
		select {
		case <-done:
		case <-time.After(detachedTurnLimit):
			cancel()
		}
	}()
	title := s.chatTitle(sessionID)
	queued := s.live.detach(sessionID, func(e agent.Event) {
		s.inbox.add(inboxApproval(sessionID, title, e))
	})
	for _, e := range queued {
		s.announceApproval(e)
	}
}

// observeChat records a chat turn's event and, once nothing owns the turn,
// keeps the approval inbox in step with it.
func (s *Server) observeChat(e agent.Event) {
	if !s.live.observe(e) {
		return
	}
	switch e.Type {
	case "approval_required":
		s.inbox.add(inboxApproval(e.SessionID, s.chatTitle(e.SessionID), e))
		s.announceApproval(e)
	case "approval_resolved":
		s.inbox.remove(func(i inboxItem) bool { return i.ID == e.ToolCallID })
		s.publish(agent.Event{Type: "approvals_changed"})
	}
}

func (s *Server) endChat(sessionID string, turn *liveTurn) {
	if s.live.endTurn(sessionID, turn) {
		s.inbox.remove(func(i inboxItem) bool { return i.SessionID == sessionID })
		s.publish(agent.Event{Type: "approvals_changed"})
	}
}

// notifyDetachedReply tells the user a reply finished while no device was
// connected to see it.
func (s *Server) notifyDetachedReply(sessionID string, err error) {
	if !s.live.detached(sessionID) || (s.Hub != nil && s.Hub.Listeners() > 0) {
		return
	}
	title, body, kind := "Jammy replied", "Your reply is ready.", "reply"
	if err != nil {
		title, body, kind = "Jammy hit a problem", "A reply did not finish.", "reply_failed"
	}
	s.notify(title, body, "id="+sessionID)
	s.addNotice(store.Notice{Key: "chat:" + sessionID, Kind: kind, Title: s.chatTitle(sessionID), SessionID: sessionID})
}

func (s *Server) announceApproval(e agent.Event) {
	s.publish(agent.Event{Type: "approvals_changed"})
	s.notify("Jammy needs approval", "A chat wants to use "+e.Name, "approvals")
}

func (s *Server) chatTitle(sessionID string) string {
	if s.Store != nil {
		if sess, err := s.Store.GetSession(context.Background(), sessionID); err == nil {
			return strings.TrimPrefix(sess.Title, "[cron] ")
		}
	}
	return "Chat"
}

func inboxApproval(sessionID, title string, e agent.Event) inboxItem {
	return inboxItem{ID: e.ToolCallID, SessionID: sessionID, Title: title, Tool: e.Name, Preview: e.Text, Reason: e.Reason, CanAlways: e.CanAlways, CreatedAt: time.Now().UTC()}
}

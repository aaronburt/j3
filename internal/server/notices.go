package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/store"
)

// Notices are what the bell in the UI lists until the user dismisses them.
// Unlike an ntfy message they stay on this server, and are kept whether or not
// a notification target is set. Approvals are not among them: those wait in
// the approval inbox until they are answered.

type noticeJSON struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Question  string    `json:"question,omitempty"`
	SessionID string    `json:"session_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) addNotice(n store.Notice) {
	if s.Store == nil {
		return
	}
	if err := s.Store.AddNotice(context.Background(), n); err != nil {
		log.Printf("notice: %v", err)
		return
	}
	s.publish(agent.Event{Type: "notices_changed"})
}

// maxBlockedNotices bounds how many hosts a day can reach the bell: the
// workspace chooses the names, and the Network filter lists them all.
const maxBlockedNotices = 20

type blockedHosts struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// first reports whether host has not been blocked in the last day, and there
// is room to say so.
func (b *blockedHosts) first(host string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for h, at := range b.seen {
		if now.Sub(at) >= 24*time.Hour {
			delete(b.seen, h)
		}
	}
	if _, ok := b.seen[host]; ok || len(b.seen) >= maxBlockedNotices {
		return false
	}
	if b.seen == nil {
		b.seen = map[string]time.Time{}
	}
	b.seen[host] = now
	return true
}

// NoticeBlocked records a blocked request, at most once a day for each host.
// It does not wait for the database, since the proxy calls it.
func (s *Server) NoticeBlocked(host string) {
	if s.Store == nil || !s.blocked.first(host, time.Now()) {
		return
	}
	go func() {
		key := "blocked:" + host
		// Covers a restart, which empties the list above.
		if noticed, err := s.Store.NoticedToday(context.Background(), key); err != nil || noticed {
			return
		}
		s.addNotice(store.Notice{Key: key, Kind: "blocked", Title: host})
	}()
}

func (s *Server) listNotices(w http.ResponseWriter, r *http.Request) {
	notices, err := s.Store.Notices(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]noticeJSON, 0, len(notices))
	for _, n := range notices {
		out = append(out, noticeJSON{ID: n.ID, Kind: n.Kind, Title: n.Title, Question: n.Question, SessionID: n.SessionID, CreatedAt: n.CreatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) dismissNotice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	s.dismissed(w, s.Store.DismissNotice(r.Context(), id))
}

func (s *Server) dismissNotices(w http.ResponseWriter, r *http.Request) {
	upTo, err := strconv.ParseInt(r.URL.Query().Get("up_to"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "up_to must be a notice id"})
		return
	}
	s.dismissed(w, s.Store.DismissNotices(r.Context(), upTo))
}

func (s *Server) dismissed(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notice not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		s.publish(agent.Event{Type: "notices_changed"})
		w.WriteHeader(http.StatusNoContent)
	}
}

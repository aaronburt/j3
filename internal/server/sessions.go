package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

type sessionJSON struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	ParentID  string    `json:"parent_id,omitempty"`
	Goal      bool      `json:"goal,omitempty"`
	TokensIn  int       `json:"tokens_in"`
	TokensOut int       `json:"tokens_out"`
	CostUSD   float64   `json:"cost_usd"`
	UpdatedAt time.Time `json:"updated_at"`
}

type messageJSON struct {
	ID         int64           `json:"id"`
	Role       string          `json:"role"`
	Text       string          `json:"text"`
	Payload    json.RawMessage `json:"payload"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	TokensIn   int             `json:"tokens_in"`
	TokensOut  int             `json:"tokens_out"`
	CostUSD    float64         `json:"cost_usd"`
	CreatedAt  time.Time       `json:"created_at"`
	// Card is set on the result of a show_card call.
	Card *agent.CardView `json:"card,omitempty"`
	// CardAnswer is set on a user message that answers a card still in the chat.
	CardAnswer *agent.CardAnswer `json:"card_answer,omitempty"`
}

type searchHitJSON struct {
	MessageID int64  `json:"message_id"`
	SessionID string `json:"session_id"`
	Snippet   string `json:"snippet"`
}

func (s *Server) sessionResponse(ctx context.Context, x store.Session) (sessionJSON, error) {
	tokensIn, tokensOut, costUSD, err := s.Store.SessionCost(ctx, x.ID)
	if err != nil {
		return sessionJSON{}, err
	}
	return sessionJSON{
		ID:        x.ID,
		Title:     x.Title,
		Provider:  x.Provider,
		Model:     x.Model,
		ParentID:  x.ParentID,
		Goal:      x.Goal,
		TokensIn:  tokensIn,
		TokensOut: tokensOut,
		CostUSD:   costUSD,
		UpdatedAt: x.UpdatedAt,
	}, nil
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListSessions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	costs, err := s.Store.SessionCosts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]sessionJSON, len(list))
	for i, x := range list {
		c := costs[x.ID]
		out[i] = sessionJSON{
			ID:        x.ID,
			Title:     x.Title,
			Provider:  x.Provider,
			Model:     x.Model,
			ParentID:  x.ParentID,
			Goal:      x.Goal,
			TokensIn:  c.TokensIn,
			TokensOut: c.TokensOut,
			CostUSD:   c.CostUSD,
			UpdatedAt: x.UpdatedAt,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title    string `json:"title"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	rc := s.Config.Load()
	if req.Provider == "" {
		req.Provider = rc.DefaultProvider
	}
	req.Provider = strings.TrimSpace(req.Provider)
	if req.Model == "" {
		req.Model = rc.DefaultModel
	}
	req.Model = config.NormalizeModelID(req.Provider, req.Model)
	if req.Provider == "" || req.Model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no default provider or model configured"})
		return
	}
	if req.Title == "" {
		req.Title = "New session"
	}
	sess := store.Session{ID: newID(), Title: req.Title, Provider: req.Provider, Model: req.Model}
	if err := s.Store.CreateSession(r.Context(), sess); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.publishSessionsChanged(sess.ID)
	writeJSON(w, http.StatusCreated, sessionJSON{ID: sess.ID, Title: sess.Title, Provider: sess.Provider, Model: sess.Model})
}

func (s *Server) updateSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Title    *string `json:"title"`
		Provider *string `json:"provider"`
		Model    *string `json:"model"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var title, provider, model *string
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" || utf8.RuneCountInString(t) > 200 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be non-empty and at most 200 characters"})
			return
		}
		title = &t
	}
	if req.Provider != nil {
		p := strings.TrimSpace(*req.Provider)
		if _, ok := s.Config.Load().Providers[p]; !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown provider"})
			return
		}
		provider = &p
	}
	if req.Model != nil {
		m := strings.TrimSpace(*req.Model)
		if req.Provider != nil {
			m = config.NormalizeModelID(*req.Provider, m)
		} else if sess, err := s.Store.GetSession(r.Context(), id); err == nil {
			m = config.NormalizeModelID(sess.Provider, m)
		}
		if m == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "model must be non-empty"})
			return
		}
		model = &m
	}
	if err := s.Store.UpdateSession(r.Context(), id, title, provider, model); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	sess, err := s.Store.GetSession(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out, err := s.sessionResponse(r.Context(), sess)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteSession(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.live.cancel(r.PathValue("id"))
	s.publishSessionsChanged(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// publishSessionsChanged tells every connected device to refetch the session list.
func (s *Server) publishSessionsChanged(id string) {
	if s.Hub != nil {
		s.Hub.Publish(agent.Event{Type: "session_updated", SessionID: id})
	}
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetSession(r.Context(), id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}
	rows, err := s.Store.Messages(r.Context(), id, 0)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	cards := map[string]*agent.CardView{}
	for _, c := range agent.Cards(rows) {
		cards[c.ID] = c
	}
	out := make([]messageJSON, len(rows))
	for i, m := range rows {
		out[i] = messageJSON{ID: m.ID, Role: m.Role, Text: m.Text, Payload: json.RawMessage(m.PayloadJSON), ToolCallID: m.ToolCallID,
			TokensIn: m.TokensIn, TokensOut: m.TokensOut, CostUSD: m.CostUSD, CreatedAt: m.CreatedAt}
		switch m.Role {
		case "tool":
			out[i].Card = cards[m.ToolCallID]
		case "user":
			if ans := agent.AnswerOf(m); ans != nil && cards[ans.Card] != nil {
				out[i].CardAnswer = ans
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func isFTSSyntaxError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "fts5") && strings.Contains(msg, "syntax error")
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q is required"})
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		if n > 200 {
			n = 200
		}
		limit = n
	}
	phrase := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
	hits, err := s.Store.SearchMessages(r.Context(), phrase, limit)
	if err != nil {
		if isFTSSyntaxError(err) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid search query"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]searchHitJSON, len(hits))
	for i, h := range hits {
		out[i] = searchHitJSON{MessageID: h.MessageID, SessionID: h.SessionID, Snippet: h.Snippet}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	mid, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if err != nil || mid <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid message id"})
		return
	}
	if s.live.running(sessionID) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "stop the running reply before deleting messages"})
		return
	}
	if err := s.Store.DeleteMessage(r.Context(), sessionID, mid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "message not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if s.Hub != nil {
		s.Hub.Publish(agent.Event{Type: "messages_deleted", SessionID: sessionID, Text: strconv.FormatInt(mid, 10)})
	}
	w.WriteHeader(http.StatusNoContent)
}

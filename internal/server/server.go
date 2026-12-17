package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/store"
)

type Server struct {
	Store       *store.Store
	Agent       *agent.Agent
	Config      *config.Holder
	Allow       *proxy.Allowlist
	Hub         *Hub
	Cron        CronControl
	Origins     []string
	AccessToken string
	SessionKey  []byte
}

type clientMessage struct {
	Type       string `json:"type"`
	SessionID  string `json:"session_id"`
	Prompt     string `json:"prompt"`
	ToolCallID string `json:"tool_call_id"`
	Approve    bool   `json:"approve"`
}

type sessionJSON struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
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
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/logout", s.authLogout)
	mux.HandleFunc("GET /api/auth/me", s.authMe)
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("POST /api/sessions", s.createSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.listMessages)
	mux.HandleFunc("GET /api/egress/allowlist", s.listEgressAllowlist)
	mux.HandleFunc("POST /api/egress/allowlist", s.addEgressAllowlist)
	mux.HandleFunc("DELETE /api/egress/allowlist/{domain}", s.deleteEgressAllowlist)
	mux.HandleFunc("GET /api/egress/audit", s.egressAudit)
	mux.HandleFunc("GET /api/crons", s.listCrons)
	mux.HandleFunc("POST /api/crons", s.createCron)
	mux.HandleFunc("PUT /api/crons/{id}", s.updateCron)
	mux.HandleFunc("DELETE /api/crons/{id}", s.deleteCron)
	mux.HandleFunc("POST /api/crons/{id}/run", s.runCron)
	mux.HandleFunc("GET /ws", s.ws)
	return s.requireAuth(mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListSessions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]sessionJSON, len(list))
	for i, x := range list {
		out[i] = sessionJSON{x.ID, x.Title, x.Provider, x.Model, x.UpdatedAt}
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
	if req.Model == "" {
		req.Model = rc.DefaultModel
	}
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
	writeJSON(w, http.StatusCreated, sessionJSON{ID: sess.ID, Title: sess.Title, Provider: sess.Provider, Model: sess.Model})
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
	out := make([]messageJSON, len(rows))
	for i, m := range rows {
		out[i] = messageJSON{m.ID, m.Role, m.Text, json.RawMessage(m.PayloadJSON), m.ToolCallID, m.TokensIn, m.TokensOut, m.CostUSD, m.CreatedAt}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.Origins})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := r.Context()

	var (
		cancelTurn context.CancelFunc
		done       chan struct{}
	)
	send := func(v any) {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		wsjson.Write(wctx, conn, v)
	}
	events, unsubscribe := s.Hub.Subscribe()
	defer unsubscribe()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-events:
				send(e)
			}
		}
	}()
	defer func() {
		if cancelTurn != nil {
			cancelTurn()
			<-done
		}
	}()

	for {
		var msg clientMessage
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return
		}
		switch msg.Type {
		case "prompt_send":
			if done != nil {
				select {
				case <-done:
					done = nil
				default:
					send(agent.Event{Type: "error", SessionID: msg.SessionID, Text: "a turn is already running"})
					continue
				}
			}
			turnCtx, cancel := context.WithCancel(ctx)
			cancelTurn = cancel
			done = make(chan struct{})
			go func(m clientMessage, finished chan struct{}) {
				defer close(finished)
				defer cancel()
				err := s.Agent.Run(turnCtx, m.SessionID, m.Prompt, func(e agent.Event) { send(e) })
				switch {
				case errors.Is(err, context.Canceled):
					send(agent.Event{Type: "turn_done", SessionID: m.SessionID, Text: "cancelled"})
				case err != nil:
					send(agent.Event{Type: "error", SessionID: m.SessionID, Text: err.Error()})
					send(agent.Event{Type: "turn_done", SessionID: m.SessionID})
				}
			}(msg, done)
		case "turn_cancel":
			if cancelTurn != nil {
				cancelTurn()
			}
		case "approval_reply":
			if s.Agent.Approvals != nil {
				s.Agent.Approvals.Reply(msg.ToolCallID, msg.Approve)
			}
		}
	}
}

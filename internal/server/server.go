package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/store"
)

type Server struct {
	Store           *store.Store
	Agent           *agent.Agent
	Brain           *agent.Brain
	Config          *config.Holder
	Cipher          *config.Cipher
	WorkspaceHealth func(ctx context.Context) (ipc.HealthResponse, error)
	SearxngURL      string
	BrowserCDP      string
	Allow           *proxy.Allowlist
	Hub             *Hub
	Cron            CronControl
	SyncProviders   func(rc *config.RuntimeConfig) error
	settingsMu      sync.Mutex
	introMu         sync.Mutex
	introNow        func() time.Time
	Origins         []string
	AccessToken     string
	SessionKey      []byte
	PTY             func(ctx context.Context, id string) (*websocket.Conn, error)
}

type clientMessage struct {
	Type        string             `json:"type"`
	SessionID   string             `json:"session_id"`
	Prompt      string             `json:"prompt"`
	Attachments []agent.Attachment `json:"attachments,omitempty"`
	ToolCallID  string             `json:"tool_call_id"`
	Approve     bool               `json:"approve"`
	ID          string             `json:"id"`
	Data        string             `json:"data"`
	Cols        int                `json:"cols"`
	Rows        int                `json:"rows"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/logout", s.authLogout)
	mux.HandleFunc("GET /api/auth/me", s.authMe)
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("POST /api/sessions", s.createSession)
	mux.HandleFunc("PATCH /api/sessions/{id}", s.updateSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.deleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.listMessages)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.putSettings)
	mux.HandleFunc("GET /api/intro", s.getIntro)
	mux.HandleFunc("GET /api/context", s.getContextInfo)
	mux.HandleFunc("GET /api/provider-presets", s.listProviderPresets)
	mux.HandleFunc("POST /api/uploads", s.uploadFile)
	mux.HandleFunc("GET /api/uploads/{name}", s.getUpload)
	mux.HandleFunc("POST /api/speech", s.synthesizeSpeech)
	mux.HandleFunc("GET /api/providers/{name}/models", s.listProviderModels)
	mux.HandleFunc("PUT /api/providers/{name}", s.putProvider)
	mux.HandleFunc("DELETE /api/providers/{name}", s.deleteProvider)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("GET /api/egress/allowlist", s.listEgressAllowlist)
	mux.HandleFunc("POST /api/egress/allowlist", s.addEgressAllowlist)
	mux.HandleFunc("DELETE /api/egress/allowlist/{domain}", s.deleteEgressAllowlist)
	mux.HandleFunc("GET /api/egress/audit", s.egressAudit)
	mux.HandleFunc("GET /api/soul", s.getSoul)
	mux.HandleFunc("PUT /api/soul", s.putSoul)
	mux.HandleFunc("GET /api/memory", s.getMemory)
	mux.HandleFunc("PUT /api/memory", s.putMemory)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("GET /api/skills/{name}", s.getSkill)
	mux.HandleFunc("PUT /api/skills/{name}", s.putSkill)
	mux.HandleFunc("DELETE /api/skills/{name}", s.deleteSkill)
	mux.HandleFunc("GET /api/mcp", s.listMCP)
	mux.HandleFunc("PUT /api/mcp", s.putMCP)
	mux.HandleFunc("GET /api/mcp/status", s.getMCPStatus)
	mux.HandleFunc("POST /api/mcp/test", s.testMCP)
	mux.HandleFunc("POST /api/mcp/{name}/refresh", s.refreshMCP)
	mux.HandleFunc("POST /api/mcp/{name}/reconnect", s.reconnectMCP)
	mux.HandleFunc("GET /api/crons", s.listCrons)
	mux.HandleFunc("POST /api/crons", s.createCron)
	mux.HandleFunc("PUT /api/crons/{id}", s.updateCron)
	mux.HandleFunc("DELETE /api/crons/{id}", s.deleteCron)
	mux.HandleFunc("POST /api/crons/{id}/run", s.runCron)
	mux.HandleFunc("GET /ws", s.ws)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})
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

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.Origins})
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	defer conn.CloseNow()
	ctx, cancelWS := context.WithCancel(r.Context())
	defer cancelWS()

	var (
		cancelTurn context.CancelFunc
		done       chan struct{}
		writeMu    sync.Mutex
	)
	send := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return wsjson.Write(wctx, conn, v)
	}
	if s.Hub != nil {
		events, unsubscribe := s.Hub.Subscribe()
		doneForward := make(chan struct{})
		go func() {
			defer close(doneForward)
			for {
				select {
				case <-ctx.Done():
					return
				case e, ok := <-events:
					if !ok {
						return
					}
					send(e)
				}
			}
		}()
		defer func() {
			unsubscribe()
			cancelWS()
			<-doneForward
		}()
	}
	pty := newPTYHub(ctx, s.PTY, send)
	defer pty.closeAll()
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
			attachments, err := validateAttachments(msg.Attachments)
			if err != nil {
				send(agent.Event{Type: "error", SessionID: msg.SessionID, Text: err.Error()})
				continue
			}
			msg.Attachments = attachments
			turnCtx, cancel := context.WithCancel(ctx)
			cancelTurn = cancel
			done = make(chan struct{})
			go func(m clientMessage, finished chan struct{}) {
				defer close(finished)
				defer cancel()
				err := s.Agent.RunWithAttachments(turnCtx, m.SessionID, m.Prompt, m.Attachments, func(e agent.Event) { send(e) })
				switch {
				case errors.Is(err, context.Canceled) || turnCtx.Err() != nil:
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
		case "pty_attach":
			pty.attach(msg.ID)
		case "pty_input":
			pty.input(msg.ID, msg.Data)
		case "pty_resize":
			pty.resize(msg.ID, msg.Cols, msg.Rows)
		case "pty_detach":
			pty.detach(msg.ID)
		}
	}
}

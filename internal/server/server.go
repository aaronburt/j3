package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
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
	live            liveRegistry
	inbox           approvalInbox
	blocked         blockedHosts
	Cron            CronControl
	Goals           GoalControl
	SyncProviders   func(rc *config.RuntimeConfig) error
	settingsMu      sync.Mutex
	introMu         sync.Mutex
	introNow        func() time.Time
	Origins         []string
	AccessToken     string
	SessionKey      []byte
	PTY             func(ctx context.Context, id string) (*websocket.Conn, error)
	// PingInterval overrides wsPingInterval.
	PingInterval time.Duration
	// Version is this release, or "dev" for a build from source.
	Version string
	// Updater reaches the optional jammy-updater container. Nil without one.
	Updater  *Updater
	releases releaseCache

	authOnce     sync.Once
	logins       *loginLimiter
	epochMu      sync.Mutex
	sessionEpoch atomic.Int64
	// accountMu serialises everything that reads or writes the account.
	accountMu        sync.Mutex
	passwordFailures *loginLimiter
	ceremonyMu       sync.Mutex
	ceremonies       map[string]ceremony
}

type clientMessage struct {
	Type        string             `json:"type"`
	SessionID   string             `json:"session_id"`
	Prompt      string             `json:"prompt"`
	Goal        bool               `json:"goal,omitempty"`
	Attachments []agent.Attachment `json:"attachments,omitempty"`
	ToolCallID  string             `json:"tool_call_id"`
	Approve     bool               `json:"approve"`
	Always      bool               `json:"always,omitempty"`
	ID          string             `json:"id"`
	Data        string             `json:"data"`
	Cols        int                `json:"cols"`
	Rows        int                `json:"rows"`
	// Answer and Change are for card_answer.
	Answer agent.CardAnswer `json:"answer"`
	Change bool             `json:"change"`

	// input is the checked answer that a card_answer stands for.
	input *agent.SteerInput
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/refresh", s.authRefresh)
	mux.HandleFunc("POST /api/auth/logout", s.authLogout)
	mux.HandleFunc("POST /api/auth/logout-all", s.authLogoutAll)
	mux.HandleFunc("GET /api/auth/me", s.authMe)
	mux.HandleFunc("GET /api/auth/methods", s.authMethods)
	mux.HandleFunc("POST /api/auth/passkey/options", s.passkeyLoginOptions)
	mux.HandleFunc("POST /api/auth/passkey/login", s.passkeyLogin)
	mux.HandleFunc("GET /api/account", s.getAccount)
	mux.HandleFunc("PUT /api/account", s.putAccount)
	mux.HandleFunc("POST /api/account/totp", s.startTOTP)
	mux.HandleFunc("PUT /api/account/totp", s.confirmTOTP)
	mux.HandleFunc("DELETE /api/account/totp", s.deleteTOTP)
	mux.HandleFunc("POST /api/account/recovery-codes", s.newRecovery)
	mux.HandleFunc("POST /api/account/passkeys/options", s.passkeyRegisterOptions)
	mux.HandleFunc("POST /api/account/passkeys", s.passkeyRegister)
	mux.HandleFunc("DELETE /api/account/passkeys/{id}", s.deletePasskey)
	mux.HandleFunc("POST /api/account/keys", s.createKey)
	mux.HandleFunc("POST /api/account/keys/{id}/rotate", s.rotateKey)
	mux.HandleFunc("DELETE /api/account/keys/{id}", s.deleteKey)
	mux.HandleFunc("DELETE /api/account/devices/{id}", s.deleteDevice)
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("POST /api/sessions", s.createSession)
	mux.HandleFunc("PATCH /api/sessions/{id}", s.updateSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.deleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.listMessages)
	mux.HandleFunc("DELETE /api/sessions/{id}/messages/{mid}", s.deleteMessage)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.putSettings)
	mux.HandleFunc("GET /api/intro", s.getIntro)
	mux.HandleFunc("POST /api/intro", s.refreshIntro)
	mux.HandleFunc("GET /api/context", s.getContextInfo)
	mux.HandleFunc("GET /api/provider-presets", s.listProviderPresets)
	mux.HandleFunc("POST /api/uploads", s.uploadFile)
	mux.HandleFunc("GET /api/uploads/{name}", s.getUpload)
	mux.HandleFunc("POST /api/speech", s.synthesizeSpeech)
	mux.HandleFunc("POST /api/transcribe", s.transcribeAudio)
	mux.HandleFunc("GET /api/providers/{name}/models", s.listProviderModels)
	mux.HandleFunc("PUT /api/providers/{name}", s.putProvider)
	mux.HandleFunc("DELETE /api/providers/{name}", s.deleteProvider)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/update", s.getUpdate)
	mux.HandleFunc("POST /api/update", s.postUpdate)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("GET /api/egress/allowlist", s.listEgressAllowlist)
	mux.HandleFunc("POST /api/egress/allowlist", s.addEgressAllowlist)
	mux.HandleFunc("DELETE /api/egress/allowlist/{domain}", s.deleteEgressAllowlist)
	mux.HandleFunc("GET /api/egress/audit", s.egressAudit)
	mux.HandleFunc("GET /api/botblocks", s.listBotBlocks)
	mux.HandleFunc("DELETE /api/botblocks/{host}", s.deleteBotBlock)
	mux.HandleFunc("GET /api/allowed-scripts", s.listAllowedScripts)
	mux.HandleFunc("DELETE /api/allowed-scripts/{hash}", s.deleteAllowedScript)
	mux.HandleFunc("GET /api/activity", s.activity)
	mux.HandleFunc("GET /api/soul", s.getSoul)
	mux.HandleFunc("PUT /api/soul", s.putSoul)
	mux.HandleFunc("GET /api/heartbeat", s.getHeartbeat)
	mux.HandleFunc("PUT /api/heartbeat", s.putHeartbeat)
	mux.HandleFunc("GET /api/memory", s.getMemory)
	mux.HandleFunc("PUT /api/memory", s.putMemory)
	mux.HandleFunc("GET /api/memory/topics", s.listTopics)
	mux.HandleFunc("GET /api/memory/topics/{name}", s.getTopic)
	mux.HandleFunc("PUT /api/memory/topics/{name}", s.putTopic)
	mux.HandleFunc("DELETE /api/memory/topics/{name}", s.deleteTopic)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("GET /api/skills/{name}", s.getSkill)
	mux.HandleFunc("PUT /api/skills/{name}", s.putSkill)
	mux.HandleFunc("DELETE /api/skills/{name}", s.deleteSkill)
	mux.HandleFunc("GET /api/ssh/hosts", s.listSSHHosts)
	mux.HandleFunc("PUT /api/ssh/approvals", s.putSSHApprovals)
	mux.HandleFunc("GET /api/secrets", s.listSecrets)
	mux.HandleFunc("PUT /api/secrets/{name}", s.putSecret)
	mux.HandleFunc("DELETE /api/secrets/{name}", s.deleteSecret)
	mux.HandleFunc("GET /api/mcp", s.listMCP)
	mux.HandleFunc("PUT /api/mcp", s.putMCP)
	mux.HandleFunc("GET /api/mcp/status", s.getMCPStatus)
	mux.HandleFunc("POST /api/mcp/test", s.testMCP)
	mux.HandleFunc("POST /api/mcp/{name}/refresh", s.refreshMCP)
	mux.HandleFunc("POST /api/mcp/{name}/reconnect", s.reconnectMCP)
	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("POST /api/apps", s.createApp)
	mux.HandleFunc("DELETE /api/apps/{id}", s.deleteApp)
	mux.HandleFunc("GET /api/apps/{id}/page", s.getAppPage)
	mux.HandleFunc("PUT /api/apps/{id}/state", s.putAppState)
	mux.HandleFunc("PUT /api/apps/{id}/schedule", s.putAppSchedule)
	mux.HandleFunc("GET /api/timezone", s.getTimeZone)
	mux.HandleFunc("PUT /api/timezone", s.putTimeZone)
	mux.HandleFunc("GET /api/crons", s.listCrons)
	mux.HandleFunc("POST /api/crons", s.createCron)
	mux.HandleFunc("PUT /api/crons/{id}", s.updateCron)
	mux.HandleFunc("DELETE /api/crons/{id}", s.deleteCron)
	mux.HandleFunc("POST /api/crons/{id}/run", s.runCron)
	mux.HandleFunc("GET /api/approvals", s.listApprovals)
	mux.HandleFunc("POST /api/approvals/{id}", s.replyApproval)
	mux.HandleFunc("GET /api/notifications", s.getNotifications)
	mux.HandleFunc("PUT /api/notifications", s.putNotifications)
	mux.HandleFunc("POST /api/notifications/test", s.testNotification)
	mux.HandleFunc("GET /api/notices", s.listNotices)
	mux.HandleFunc("DELETE /api/notices", s.dismissNotices)
	mux.HandleFunc("DELETE /api/notices/{id}", s.dismissNotice)
	mux.HandleFunc("GET /api/goals", s.listGoals)
	mux.HandleFunc("POST /api/goals", s.createGoal)
	mux.HandleFunc("PUT /api/goals/{id}", s.updateGoal)
	mux.HandleFunc("DELETE /api/goals/{id}", s.deleteGoal)
	mux.HandleFunc("POST /api/goals/{id}/check", s.checkGoal)
	mux.HandleFunc("POST /api/run", s.runCode)
	mux.HandleFunc("GET /ws", s.ws)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})
	return s.blockCrossOrigin(s.requireAuth(mux))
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

// scopeAllowsMessage limits a chat key to talking: it cannot approve a tool
// call or open the terminal.
func scopeAllowsMessage(scope, kind string) bool {
	switch kind {
	case "prompt_send", "card_answer", "turn_cancel", "session_watch":
		return true
	}
	return scope == scopeFull
}

// wsPingInterval is how often an open socket is checked, and how long it has to
// answer. A phone that drops off the network never closes its socket, and its
// turns detach (and their approvals reach the inbox) only once it is closed.
const wsPingInterval = 30 * time.Second

func (s *Server) keepAlive(ctx context.Context, conn *websocket.Conn, authorized func() bool) {
	every := s.PingInterval
	if every <= 0 {
		every = wsPingInterval
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !authorized() {
			conn.Close(websocket.StatusPolicyViolation, "signed out")
			return
		}
		pctx, cancel := context.WithTimeout(ctx, every)
		err := conn.Ping(pctx)
		cancel()
		if err != nil {
			conn.CloseNow()
			return
		}
	}
}

type wsTurn struct {
	cancel context.CancelFunc
	done   chan struct{}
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
	go s.keepAlive(ctx, conn, func() bool { return s.stillAuthorized(r) })
	scope := principalFrom(r.Context()).scope

	var (
		turnsMu sync.Mutex
		turns   = map[string]*wsTurn{}
		closing bool
		waiters sync.WaitGroup
		writeMu sync.Mutex
	)
	send := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return wsjson.Write(wctx, conn, v)
	}
	var mine <-chan agent.Event
	if s.Hub != nil {
		events, unsubscribe := s.Hub.Subscribe()
		mine = events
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
	// emit writes a turn event to this connection and mirrors it to the
	// user's other connected devices so a streaming chat stays in sync.
	emit := func(e agent.Event) {
		s.observeChat(e)
		send(e)
		if s.Hub != nil {
			s.Hub.PublishExcept(mine, e)
		}
	}
	pty := newPTYHub(ctx, s.PTY, send)
	defer pty.closeAll()
	// Turns outlive the connection: closing it detaches them, it does not
	// cancel them.
	defer func() {
		turnsMu.Lock()
		closing = true
		for sessionID, turn := range turns {
			s.detachTurn(sessionID, turn.cancel, turn.done)
		}
		turnsMu.Unlock()
		waiters.Wait()
	}()

	// tryStartTurn begins a turn for m unless one is already running in the
	// same session, in which case it returns that turn's done channel so the
	// caller can wait and try again. It never blocks, and it gives up without
	// starting a turn once the connection is closing.
	tryStartTurn := func(m clientMessage) <-chan struct{} {
		turnsMu.Lock()
		if closing {
			turnsMu.Unlock()
			return nil
		}
		if existing := turns[m.SessionID]; existing != nil {
			turnsMu.Unlock()
			return existing.done
		}
		handle, herr := s.Agent.BeginTurn(m.SessionID)
		if herr != nil {
			turnsMu.Unlock()
			send(agent.Event{Type: "error", SessionID: m.SessionID, Text: herr.Error()})
			send(agent.Event{Type: "turn_done", SessionID: m.SessionID})
			return nil
		}
		turnCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		active := &wsTurn{cancel: cancel, done: make(chan struct{})}
		turns[m.SessionID] = active
		lt := s.live.begin(m.SessionID, cancel)
		turnsMu.Unlock()
		go func() {
			emit(agent.Event{Type: "turn_started", SessionID: m.SessionID})
			finished := false
			defer func() {
				active.cancel()
				s.endChat(m.SessionID, lt)
				turnsMu.Lock()
				if turns[m.SessionID] == active {
					delete(turns, m.SessionID)
				}
				close(active.done)
				turnsMu.Unlock()
				if finished {
					s.wakeGoalOf(m.SessionID)
				}
			}()
			var err error
			if m.input != nil {
				err = s.Agent.RunReply(turnCtx, handle, *m.input, emit)
			} else if m.Goal {
				err = s.Agent.RunGoal(turnCtx, handle, m.Prompt, m.Attachments, emit)
			} else {
				err = s.Agent.RunTurn(turnCtx, handle, m.Prompt, m.Attachments, emit)
			}
			switch {
			case errors.Is(err, context.Canceled) || turnCtx.Err() != nil:
				emit(agent.Event{Type: "turn_done", SessionID: m.SessionID, Text: "cancelled"})
			case err != nil:
				emit(agent.Event{Type: "error", SessionID: m.SessionID, Text: err.Error()})
				emit(agent.Event{Type: "turn_done", SessionID: m.SessionID})
			}
			// Stop is not undone by starting the goal again.
			finished = err == nil && turnCtx.Err() == nil
			if turnCtx.Err() == nil {
				s.notifyDetachedReply(m.SessionID, err)
			}
		}()
		return nil
	}

	for {
		var msg clientMessage
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return
		}
		if !s.stillAuthorized(r) {
			conn.Close(websocket.StatusPolicyViolation, "signed out")
			return
		}
		if !scopeAllowsMessage(scope, msg.Type) {
			send(agent.Event{Type: "error", SessionID: msg.SessionID, Text: "this API key is not allowed to do that"})
			continue
		}
		switch msg.Type {
		case "prompt_send", "card_answer":
			attachments, err := validateAttachments(msg.Attachments)
			if msg.Type == "card_answer" && s.Agent != nil {
				var in agent.SteerInput
				if in, err = s.Agent.CardReply(ctx, msg.SessionID, msg.Answer, msg.Change); err == nil {
					msg.input = &in
				}
			}
			if err != nil {
				turnsMu.Lock()
				active := turns[msg.SessionID] != nil
				turnsMu.Unlock()
				send(agent.Event{Type: "error", SessionID: msg.SessionID, Text: err.Error()})
				if !active {
					send(agent.Event{Type: "turn_done", SessionID: msg.SessionID})
				}
				continue
			}
			msg.Attachments = attachments
			if s.Agent == nil {
				send(agent.Event{Type: "error", SessionID: msg.SessionID, Text: "agent is not available"})
				send(agent.Event{Type: "turn_done", SessionID: msg.SessionID})
				continue
			}
			// A turn started from another device is steered the same way.
			input := agent.SteerInput{Prompt: msg.Prompt, Attachments: attachments}
			if msg.input != nil {
				input = *msg.input
			}
			if s.Agent.Steer(msg.SessionID, input) {
				continue
			}
			wait := tryStartTurn(msg)
			if wait == nil {
				continue
			}
			// The previous turn is finishing and no longer accepts steering.
			// Wait for it off the read loop so turn_cancel and approval_reply
			// messages are still read in the meantime.
			waiters.Add(1)
			go func(m clientMessage, wait <-chan struct{}) {
				defer waiters.Done()
				for wait != nil {
					<-wait
					wait = tryStartTurn(m)
				}
			}(msg, wait)
		case "turn_cancel":
			turnsMu.Lock()
			if msg.SessionID != "" {
				if turn := turns[msg.SessionID]; turn != nil {
					turn.cancel()
				} else {
					s.live.cancel(msg.SessionID)
				}
			} else {
				for _, turn := range turns {
					turn.cancel()
				}
			}
			turnsMu.Unlock()
		case "session_watch":
			for _, e := range s.live.snapshot(msg.SessionID) {
				send(e)
			}
		case "approval_reply":
			if s.Agent != nil && s.Agent.Approvals != nil {
				replyTo(s.Agent.Approvals, msg.ToolCallID, msg.Approve, msg.Always)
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

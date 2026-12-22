package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

type approvalLLM struct {
	mu    sync.Mutex
	turns []llm.Turn
	calls int
}

func (f *approvalLLM) StreamTurn(_ context.Context, _, _ string, _ []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if len(f.turns) == 0 {
		return llm.Turn{}, errors.New("no scripted turn")
	}
	t := f.turns[0]
	f.turns = f.turns[1:]
	if t.Text != "" {
		onDelta(t.Text)
	}
	return t, nil
}

type steerWSLLM struct {
	mu      sync.Mutex
	calls   [][]schemas.ChatMessage
	started chan struct{}
	once    sync.Once
}

func (f *steerWSLLM) StreamTurn(ctx context.Context, _, _ string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	f.mu.Lock()
	call := len(f.calls)
	f.calls = append(f.calls, msgs)
	f.mu.Unlock()
	if call == 0 {
		onDelta("partial ")
		f.once.Do(func() { close(f.started) })
		<-ctx.Done()
		return llm.Turn{}, ctx.Err()
	}
	onDelta("steered")
	return llm.Turn{Text: "steered", TokensIn: 2, TokensOut: 1}, nil
}

func (f *steerWSLLM) snapshot() [][]schemas.ChatMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]schemas.ChatMessage, len(f.calls))
	copy(out, f.calls)
	return out
}

func TestWSSecondPromptSteersRunningTurn(t *testing.T) {
	l := &steerWSLLM{started: make(chan struct{})}
	ts, srv := newTestServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.started:
	case <-ctx.Done():
		t.Fatal("turn did not start")
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "change course"}); err != nil {
		t.Fatal(err)
	}
	var (
		text      string
		steered   bool
		sawErrors []string
	)
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		switch e.Type {
		case "token_delta":
			text += e.Text
		case "steer_applied":
			steered = true
		case "error":
			sawErrors = append(sawErrors, e.Text)
		}
		if e.Type == "turn_done" {
			break
		}
	}
	if len(sawErrors) != 0 {
		t.Fatalf("unexpected errors: %v", sawErrors)
	}
	if !steered || text != "partial steered" {
		t.Fatalf("steered=%v text=%q", steered, text)
	}
	rows, err := srv.Store.Messages(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, r := range rows {
		roles = append(roles, r.Role+":"+r.Text)
	}
	want := []string{
		"user:hello",
		"assistant:partial ",
		"user:change course",
		"assistant:steered",
	}
	if strings.Join(roles, "|") != strings.Join(want, "|") {
		t.Fatalf("messages: got %v want %v", roles, want)
	}
	calls := l.snapshot()
	if len(calls) != 2 {
		t.Fatalf("llm calls: %d", len(calls))
	}
	found := false
	for _, m := range calls[1] {
		if m.Content != nil && m.Content.ContentStr != nil && strings.HasSuffix(*m.Content.ContentStr, "] change course") {
			found = true
		}
	}
	if !found {
		t.Fatal("steer message missing from follow-up request")
	}
}

func (f *approvalLLM) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func approvalServer(t *testing.T, l agent.LLM, configure ...func(*Server)) (*httptest.Server, *agent.Agent) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.NewHolder(&config.RuntimeConfig{DefaultProvider: "p", DefaultModel: "m", MaxSteps: 5})
	ag := &agent.Agent{
		Store: st, LLM: l, Workspace: noWorkspace{}, Config: cfg,
		Brain: &agent.Brain{Dir: t.TempDir()}, Approvals: agent.NewApprovals(),
	}
	srv := &Server{
		Store:       st,
		Config:      cfg,
		Agent:       ag,
		Hub:         NewHub(),
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
	}
	for _, c := range configure {
		c(srv)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, ag
}

func readUntil(t *testing.T, ctx context.Context, conn *websocket.Conn, typ string) agent.Event {
	t.Helper()
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type == typ {
			return e
		}
	}
}

func TestWSApprovalReply(t *testing.T) {
	l := &approvalLLM{turns: []llm.Turn{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "memory_append", Arguments: `{"text":"remember the cat"}`}}, TokensIn: 1, TokensOut: 1},
		{Text: "done", TokensIn: 1, TokensOut: 1},
	}}
	ts, ag := approvalServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	req := readUntil(t, ctx, conn, "approval_required")
	if req.SessionID != id || req.ToolCallID == "" || req.ToolCallID == "c1" || req.Name != "memory_append" || req.Text != "remember the cat" || req.Arguments != `{"text":"remember the cat"}` {
		t.Fatalf("approval event: %+v", req)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "approval_reply", ToolCallID: "other", Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "approval_reply", ToolCallID: "c1", Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "approval_reply", ToolCallID: strings.Repeat("x", 20000), Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "approval_reply", ToolCallID: req.ToolCallID, Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "approval_reply", ToolCallID: req.ToolCallID, Approve: false}); err != nil {
		t.Fatal(err)
	}
	var outputs []string
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type == "tool_output" {
			if e.ToolCallID != "c1" {
				t.Fatalf("tool output id %q", e.ToolCallID)
			}
			outputs = append(outputs, e.Text)
		}
		if e.Type == "turn_done" {
			break
		}
	}
	if len(outputs) != 1 || !strings.HasPrefix(outputs[0], "appended") {
		t.Fatalf("tool outputs: %v", outputs)
	}
	mem, err := ag.Brain.Memory()
	if err != nil || !strings.Contains(mem, "remember the cat") {
		t.Fatalf("memory: %q %v", mem, err)
	}
	msgs, err := ag.Store.Messages(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var toolMsgs int
	for _, m := range msgs {
		if m.Role == "tool" {
			toolMsgs++
			if m.ToolCallID != "c1" || !strings.HasPrefix(m.Text, "appended") {
				t.Fatalf("stored tool message: %+v", m)
			}
		}
	}
	if toolMsgs != 1 {
		t.Fatalf("stored tool messages: %d", toolMsgs)
	}
}

func TestWSRejectsMalformedJSON(t *testing.T) {
	ts, _ := approvalServer(t, &approvalLLM{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"approval_reply","approve":true`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("malformed JSON was accepted")
	}
}

func TestWSDisconnectMovesApprovalToInbox(t *testing.T) {
	l := &approvalLLM{turns: []llm.Turn{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "memory_append", Arguments: `{"text":"remember the dog"}`}}},
		{Text: "done"},
	}}
	ts, ag := approvalServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	req := readUntil(t, ctx, conn, "approval_required")
	conn.CloseNow()

	var items []inboxItem
	waitFor(t, func() bool {
		items = nil
		getJSON(t, client, ts.URL+"/api/approvals", &items)
		return len(items) == 1
	})
	if items[0].ID != req.ToolCallID || items[0].SessionID != id || items[0].Tool != "memory_append" {
		t.Fatalf("inbox: %+v", items)
	}
	// Nothing runs until the user answers.
	if mem, err := ag.Brain.Memory(); err != nil || mem != "" {
		t.Fatalf("memory changed before approval: %q %v", mem, err)
	}
	if l.callCount() != 1 {
		t.Fatalf("llm called %d times, want 1", l.callCount())
	}
	if ag.Approvals.Reply("c1", true) {
		t.Fatal("raw call id accepted")
	}

	resp, err := client.Post(ts.URL+"/api/approvals/"+req.ToolCallID, "application/json", strings.NewReader(`{"approve":true}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("reply: %d", resp.StatusCode)
	}
	waitFor(t, func() bool { return l.callCount() == 2 })
	waitFor(t, func() bool {
		mem, err := ag.Brain.Memory()
		return err == nil && strings.Contains(mem, "remember the dog")
	})
	waitFor(t, func() bool {
		items = nil
		getJSON(t, client, ts.URL+"/api/approvals", &items)
		return len(items) == 0
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
	}
}

func getJSON(t *testing.T, client *http.Client, url string, out any) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}

func newOriginsServer(t *testing.T, l agent.LLM, origins []string) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.NewHolder(&config.RuntimeConfig{DefaultProvider: "p", DefaultModel: "m", MaxSteps: 3})
	srv := &Server{
		Store:       st,
		Config:      cfg,
		Agent:       &agent.Agent{Store: st, LLM: l, Workspace: noWorkspace{}, Config: cfg},
		Origins:     origins,
		Hub:         NewHub(),
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func wsEndpoint(ts *httptest.Server) string {
	return "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
}

func loginCookie(t *testing.T, ts *httptest.Server) *http.Cookie {
	t.Helper()
	resp := loginRequest(t, ts, testAccessToken)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	return sessionCookie(t, resp)
}

func cookieHeader(c *http.Cookie) http.Header {
	return http.Header{"Cookie": []string{c.Name + "=" + c.Value}}
}

func TestWebSocketForeignOriginWithCookie(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	cookie := loginCookie(t, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := cookieHeader(cookie)
	header.Set("Origin", "http://evil.example")
	_, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: header})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
}

func TestWebSocketMatchingOriginWithCookieTurn(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	cookie := loginCookie(t, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	header := cookieHeader(cookie)
	header.Set("Origin", ts.URL)
	conn, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	var types []string
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		types = append(types, e.Type)
		if e.Type == "turn_done" {
			break
		}
	}
	if strings.Join(types, ",") != "turn_started,user_message,token_delta,cost_update,turn_done" {
		t.Fatalf("%v", types)
	}
}

func TestWebSocketMatchingOriginWithoutCookie(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
}

func TestWebSocketAllowedOriginWithCookie(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, []string{"jammy.example.com"})
	cookie := loginCookie(t, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := cookieHeader(cookie)
	header.Set("Origin", "https://jammy.example.com")
	conn, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestWebSocketNoOriginWithBearer(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestWebSocketRejectsOversizedMessage(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
	payload := `{"type":"prompt_send","session_id":"missing","prompt":"` + strings.Repeat("x", 1<<20) + `"}`
	if writeErr := conn.Write(ctx, websocket.MessageText, []byte(payload)); writeErr != nil {
		if ctx.Err() != nil {
			t.Fatalf("write timed out: %v", writeErr)
		}
		return
	}
	var e agent.Event
	readErr := wsjson.Read(ctx, conn, &e)
	if readErr == nil {
		t.Fatalf("oversized message was accepted: %+v", e)
	}
	if status := websocket.CloseStatus(readErr); status != websocket.StatusMessageTooBig {
		t.Fatalf("close status %d err %v", status, readErr)
	}
}

func TestWebSocketAcceptsMessageUnderReadLimit(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: "missing", Prompt: strings.Repeat("x", 1<<20/2)}); err != nil {
		t.Fatal(err)
	}
	var e agent.Event
	for e.Type == "" || e.Type == "turn_started" {
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
	}
	if e.Type != "error" {
		t.Fatalf("event %+v", e)
	}
}

func TestWSApprovalReplyWithoutAgent(t *testing.T) {
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(s *Server) { s.Agent = nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]any{"type": "approval_reply", "tool_call_id": "approval_x", "approve": true}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, map[string]any{"type": "prompt_send", "session_id": "s1", "prompt": "hi"}); err != nil {
		t.Fatal(err)
	}
	e := readUntil(t, ctx, conn, "error")
	if e.Text != "agent is not available" {
		t.Fatalf("error = %q", e.Text)
	}
}

package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/store"
)

type fakeLLM struct {
	block chan struct{}
}

func (f *fakeLLM) StreamTurn(ctx context.Context, _, _ string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	if f.block != nil {
		<-ctx.Done()
		return llm.Turn{}, ctx.Err()
	}
	onDelta("hi")
	return llm.Turn{Text: "hi", TokensIn: 3, TokensOut: 1, CostUSD: 0.5}, nil
}

type noWorkspace struct{}

func (noWorkspace) ExecStream(context.Context, ipc.ExecRequest, func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	return ipc.ExecChunk{}, nil
}
func (noWorkspace) FileRead(context.Context, ipc.FileReadRequest) (ipc.FileReadResponse, error) {
	return ipc.FileReadResponse{}, nil
}
func (noWorkspace) FileWrite(context.Context, ipc.FileWriteRequest) error { return nil }
func (noWorkspace) FilePatch(context.Context, ipc.FilePatchRequest) error { return nil }
func (noWorkspace) FileSearch(context.Context, ipc.FileSearchRequest) (ipc.FileSearchResponse, error) {
	return ipc.FileSearchResponse{}, nil
}

const testAccessToken = "test-access-token"

var testSessionKey = func() []byte {
	sum := sha256.Sum256([]byte("jammy-session-v1:test-master-key"))
	return sum[:]
}()

func newTestServer(t *testing.T, l agent.LLM) (*httptest.Server, *Server) {
	return newTestServerWith(t, l, nil)
}

func newTestServerWith(t *testing.T, l agent.LLM, configure func(*Server)) (*httptest.Server, *Server) {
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
		Allow:       proxy.NewAllowlist(),
		Hub:         NewHub(),
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
	}
	if configure != nil {
		configure(srv)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func newServer(t *testing.T, l agent.LLM) *httptest.Server {
	t.Helper()
	ts, _ := newTestServer(t, l)
	return ts
}

func loginClient(t *testing.T, ts *httptest.Server) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, err := client.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"`+testAccessToken+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	return client
}

func authHeader() http.Header {
	return http.Header{"Authorization": []string{"Bearer " + testAccessToken}}
}

func createSession(t *testing.T, client *http.Client, ts *httptest.Server) string {
	t.Helper()
	resp, err := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title":"t"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s sessionJSON
	json.NewDecoder(resp.Body).Decode(&s)
	if resp.StatusCode != 201 || s.ID == "" || s.Provider != "p" || s.Model != "m" {
		t.Fatalf("%d %+v", resp.StatusCode, s)
	}
	return s.ID
}

func TestTurnOverWebSocketAndHistory(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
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
	if strings.Join(types, ",") != "token_delta,cost_update,turn_done" {
		t.Fatalf("%v", types)
	}

	resp, err := client.Get(ts.URL + "/api/sessions/" + id + "/messages")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var msgs []messageJSON
	json.NewDecoder(resp.Body).Decode(&msgs)
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Text != "hi" || msgs[1].CostUSD != 0.5 {
		t.Fatalf("%+v", msgs)
	}

	list, err := client.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer list.Body.Close()
	var sessions []sessionJSON
	json.NewDecoder(list.Body).Decode(&sessions)
	if len(sessions) != 1 {
		t.Fatalf("%+v", sessions)
	}
	missing, err := client.Get(ts.URL + "/api/sessions/nope/messages")
	if err != nil {
		t.Fatal(err)
	}
	missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Errorf("missing session: %d", missing.StatusCode)
	}
}

func TestTurnCancel(t *testing.T) {
	ts := newServer(t, &fakeLLM{block: make(chan struct{})})
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"})
	wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "again"})
	var e agent.Event
	if err := wsjson.Read(ctx, conn, &e); err != nil || e.Type != "error" || !strings.Contains(e.Text, "already running") {
		t.Fatalf("%+v %v", e, err)
	}
	wsjson.Write(ctx, conn, clientMessage{Type: "turn_cancel"})
	if err := wsjson.Read(ctx, conn, &e); err != nil || e.Type != "turn_done" || e.Text != "cancelled" {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestWebSocketRejectsForeignOrigin(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := authHeader()
	header.Set("Origin", "https://evil.example")
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{
		HTTPHeader: header,
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %v %v", resp, err)
	}
}

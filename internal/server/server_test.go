package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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
func (noWorkspace) FileReadBytes(context.Context, ipc.FileReadBytesRequest) ([]byte, error) {
	return nil, errors.New("no such file")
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
	ts, srv, _ := newTestServerConfigured(t, l, configure)
	return ts, srv
}

func newServerWithStore(t *testing.T, l agent.LLM) (*httptest.Server, *store.Store) {
	t.Helper()
	ts, _, st := newTestServerConfigured(t, l, nil)
	return ts, st
}

func newTestServerWithStore(t *testing.T, l agent.LLM) (*httptest.Server, *Server, *store.Store) {
	t.Helper()
	return newTestServerConfigured(t, l, nil)
}

func newTestServerConfigured(t *testing.T, l agent.LLM, configure func(*Server)) (*httptest.Server, *Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.NewHolder(&config.RuntimeConfig{
		Providers:       map[string]config.Provider{"p": {Name: "p"}, "q": {Name: "q"}},
		DefaultProvider: "p",
		DefaultModel:    "m",
		MaxSteps:        3,
	})
	brain := &agent.Brain{Dir: t.TempDir()}
	srv := &Server{
		Store:       st,
		Config:      cfg,
		Agent:       &agent.Agent{Store: st, LLM: l, Workspace: noWorkspace{}, Config: cfg, Brain: brain, Approvals: agent.NewApprovals()},
		Brain:       brain,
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
	return ts, srv, st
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
	if strings.Join(types, ",") != "turn_started,user_message,token_delta,cost_update,turn_done" {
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
	l := &steerWSLLM{started: make(chan struct{})}
	ts := newServer(t, l)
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
	select {
	case <-l.started:
	case <-ctx.Done():
		t.Fatal("turn did not start")
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "turn_cancel", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	var e agent.Event
	for {
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type == "turn_done" {
			break
		}
	}
	if e.Text != "cancelled" {
		t.Fatalf("turn_done: %+v", e)
	}
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "after cancel"}); err != nil {
		t.Fatal(err)
	}
	var got string
	for {
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type == "token_delta" {
			got += e.Text
		}
		if e.Type == "turn_done" {
			break
		}
	}
	if got != "steered" {
		t.Fatalf("response after cancel: %q", got)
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

func TestPatchSession(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	id := createSession(t, client, ts)

	cases := []struct {
		name  string
		body  string
		title string
		prov  string
		model string
	}{
		{"title", `{"title":"renamed"}`, "renamed", "p", "m"},
		{"provider", `{"provider":"q"}`, "renamed", "q", "m"},
		{"model", `{"model":"m2"}`, "renamed", "q", "m2"},
		{"trimmed", `{"title":"  padded  ","provider":" q ","model":" m3 "}`, "padded", "q", "m3"},
	}
	for _, tc := range cases {
		resp, data := doRequest(t, client, http.MethodPatch, ts.URL+"/api/sessions/"+id, tc.body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d %s", tc.name, resp.StatusCode, data)
		}
		var got sessionJSON
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.Title != tc.title || got.Provider != tc.prov || got.Model != tc.model || got.ID != id {
			t.Fatalf("%s: %+v", tc.name, got)
		}
	}

	bad := []struct {
		name string
		path string
		body string
	}{
		{"empty title", "/api/sessions/" + id, `{"title":""}`},
		{"blank title", "/api/sessions/" + id, `{"title":"   "}`},
		{"long title", "/api/sessions/" + id, `{"title":"` + strings.Repeat("a", 201) + `"}`},
		{"unknown provider", "/api/sessions/" + id, `{"provider":"nope"}`},
		{"blank provider", "/api/sessions/" + id, `{"provider":"   "}`},
		{"empty model", "/api/sessions/" + id, `{"model":""}`},
		{"blank model", "/api/sessions/" + id, `{"model":"   "}`},
		{"invalid json", "/api/sessions/" + id, `{"title":`},
	}
	for _, tc := range bad {
		resp, data := doRequest(t, client, http.MethodPatch, ts.URL+tc.path, tc.body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status %d %s", tc.name, resp.StatusCode, data)
		}
	}
	resp, data := doRequest(t, client, http.MethodPatch, ts.URL+"/api/sessions/missing", `{"title":"x"}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing: status %d %s", resp.StatusCode, data)
	}
}

func TestDeleteSessionAndCosts(t *testing.T) {
	ts, st := newServerWithStore(t, &fakeLLM{})
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	if _, err := st.AddMessage(context.Background(), store.Message{
		SessionID: id, Role: "user", Text: "deletable elephant", TokensIn: 4, TokensOut: 2, CostUSD: 0.25,
	}); err != nil {
		t.Fatal(err)
	}

	resp, data := doRequest(t, client, http.MethodGet, ts.URL+"/api/sessions", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, data)
	}
	var sessions []sessionJSON
	if err := json.Unmarshal(data, &sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].TokensIn != 4 || sessions[0].TokensOut != 2 || sessions[0].CostUSD != 0.25 {
		t.Fatalf("%+v", sessions)
	}

	resp, data = doRequest(t, client, http.MethodDelete, ts.URL+"/api/sessions/"+id, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d %s", resp.StatusCode, data)
	}
	resp, data = doRequest(t, client, http.MethodGet, ts.URL+"/api/sessions/"+id+"/messages", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("messages after delete: %d %s", resp.StatusCode, data)
	}
	resp, data = doRequest(t, client, http.MethodDelete, ts.URL+"/api/sessions/"+id, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("delete missing: %d %s", resp.StatusCode, data)
	}
	resp, data = doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q=elephant", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(data)) != "[]" {
		t.Fatalf("search after delete: %d %s", resp.StatusCode, data)
	}
}

func TestSearch(t *testing.T) {
	ts, st := newServerWithStore(t, &fakeLLM{})
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	mid, err := st.AddMessage(context.Background(), store.Message{
		SessionID: id, Role: "user", Text: "the quick brown fox jumps",
	})
	if err != nil {
		t.Fatal(err)
	}

	resp, data := doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q=quick+brown", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search: %d %s", resp.StatusCode, data)
	}
	var hits []searchHitJSON
	if err := json.Unmarshal(data, &hits); err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].MessageID != mid || hits[0].SessionID != id || !strings.Contains(hits[0].Snippet, "quick") {
		t.Fatalf("%+v", hits)
	}

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"missing q", "/api/search"},
		{"empty q", "/api/search?q="},
		{"blank q", "/api/search?q=+"},
		{"bad limit", "/api/search?q=quick&limit=abc"},
		{"zero limit", "/api/search?q=quick&limit=0"},
	} {
		resp, data := doRequest(t, client, http.MethodGet, ts.URL+tc.url, "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", tc.name, resp.StatusCode, data)
		}
	}

	for _, q := range []string{"quick+%22brown", "%2A", "%22", "quick+OR+jumps", "quick*"} {
		resp, data := doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q="+q, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("q=%s: %d %s", q, resp.StatusCode, data)
		}
	}

	resp, data = doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q=quick&limit=999", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("large limit: %d %s", resp.StatusCode, data)
	}
}

func TestSearchLimitCap(t *testing.T) {
	ts, st := newServerWithStore(t, &fakeLLM{})
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	for i := 0; i < 205; i++ {
		if _, err := st.AddMessage(context.Background(), store.Message{SessionID: id, Role: "user", Text: "bulk entry"}); err != nil {
			t.Fatal(err)
		}
	}
	resp, data := doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q=bulk&limit=999", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search: %d %s", resp.StatusCode, data)
	}
	var hits []searchHitJSON
	if err := json.Unmarshal(data, &hits); err != nil {
		t.Fatal(err)
	}
	if len(hits) != 200 {
		t.Fatalf("hits %d", len(hits))
	}
}

func TestSearchInternalError(t *testing.T) {
	ts, st := newServerWithStore(t, &fakeLLM{})
	client := loginClient(t, ts)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	resp, data := doRequest(t, client, http.MethodGet, ts.URL+"/api/search?q=anything", "")
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("closed store: %d %s", resp.StatusCode, data)
	}
}

func TestIsFTSSyntaxError(t *testing.T) {
	if !isFTSSyntaxError(errors.New(`fts5: syntax error near "x"`)) {
		t.Error("expected fts5 syntax error to be recognized")
	}
	if isFTSSyntaxError(errors.New("sql: database is closed")) {
		t.Error("unrelated error misclassified")
	}
}

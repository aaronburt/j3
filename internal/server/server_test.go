package server

import (
	"context"
	"encoding/json"
	"net/http"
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

func newServer(t *testing.T, l agent.LLM) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.NewHolder(&config.RuntimeConfig{DefaultProvider: "p", DefaultModel: "m", MaxSteps: 3})
	srv := &Server{Store: st, Config: cfg, Agent: &agent.Agent{Store: st, LLM: l, Workspace: noWorkspace{}, Config: cfg}}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func createSession(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	resp, err := http.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title":"t"}`))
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
	id := createSession(t, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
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

	resp, err := http.Get(ts.URL + "/api/sessions/" + id + "/messages")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var msgs []messageJSON
	json.NewDecoder(resp.Body).Decode(&msgs)
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Text != "hi" || msgs[1].CostUSD != 0.5 {
		t.Fatalf("%+v", msgs)
	}

	list, err := http.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer list.Body.Close()
	var sessions []sessionJSON
	json.NewDecoder(list.Body).Decode(&sessions)
	if len(sessions) != 1 {
		t.Fatalf("%+v", sessions)
	}
	missing, err := http.Get(ts.URL + "/api/sessions/nope/messages")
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
	id := createSession(t, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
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
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %v %v", resp, err)
	}
}

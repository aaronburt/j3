package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/llm"
)

func TestWSTurnSurvivesDisconnectAndCanBeRejoined(t *testing.T) {
	l := &steerWSLLM{started: make(chan struct{})}
	ts, srv := newTestServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	a := dial()
	if err := wsjson.Write(ctx, a, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	readUntilType(t, ctx, a, "token_delta")
	a.CloseNow()
	waitFor(t, func() bool { return srv.live.detached(id) })

	b := dial()
	if err := wsjson.Write(ctx, b, clientMessage{Type: "session_watch", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	replay := readUntilType(t, ctx, b, "token_delta")
	if replay[len(replay)-1].Text != "partial " {
		t.Fatalf("replay: %+v", replay)
	}
	if err := wsjson.Write(ctx, b, clientMessage{Type: "turn_cancel", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	readUntilType(t, ctx, b, "turn_done")
	waitFor(t, func() bool { return !srv.live.running(id) })
}

func TestDeleteSessionCancelsItsDetachedTurn(t *testing.T) {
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
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	readUntilType(t, ctx, conn, "token_delta")
	conn.CloseNow()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, ts.URL+"/api/sessions/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	waitFor(t, func() bool { return !srv.live.running(id) })
}

func TestAuthRefresh(t *testing.T) {
	ts := newOriginsServer(t, &fakeLLM{}, nil)
	cookie := loginCookie(t, ts)
	post := func(path string, header http.Header) *http.Response {
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header = header
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	resp := post("/api/auth/refresh", cookieHeader(cookie))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("refresh: %d", resp.StatusCode)
	}
	fresh := sessionCookie(t, resp)
	if resp := post("/api/auth/refresh", authHeader()); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("refresh with bearer token: %d", resp.StatusCode)
	}
	if resp := post("/api/auth/logout-all", cookieHeader(fresh)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout-all: %d", resp.StatusCode)
	}
	if resp := post("/api/auth/refresh", cookieHeader(fresh)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("refresh after logout-all: %d", resp.StatusCode)
	}
}

// A phone that loses its network leaves the socket open and silent.
func TestWSSilentClientDetachesAndQueuesItsApproval(t *testing.T) {
	l := &approvalLLM{turns: []llm.Turn{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "memory_append", Arguments: `{"text":"later"}`}}},
		{Text: "done"},
	}}
	ts, ag := approvalServer(t, l, func(s *Server) { s.PingInterval = 200 * time.Millisecond })
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	req := readUntil(t, ctx, conn, "approval_required")

	// Not reading means not answering pings.
	var items []inboxItem
	waitFor(t, func() bool {
		items = nil
		getJSON(t, client, ts.URL+"/api/approvals", &items)
		return len(items) == 1
	})
	if items[0].ID != req.ToolCallID || items[0].SessionID != id {
		t.Fatalf("inbox: %+v", items)
	}
	if !ag.Approvals.Reply(req.ToolCallID, false) {
		t.Fatal("approval no longer waiting")
	}
	waitFor(t, func() bool { return l.callCount() == 2 })
}

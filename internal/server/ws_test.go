package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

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
	if strings.Join(types, ",") != "token_delta,cost_update,turn_done" {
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
	if err := wsjson.Read(ctx, conn, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "error" {
		t.Fatalf("event %+v", e)
	}
}

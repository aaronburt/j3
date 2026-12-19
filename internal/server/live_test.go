package server

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
)

func readUntilType(t *testing.T, ctx context.Context, conn *websocket.Conn, typ string) []agent.Event {
	t.Helper()
	var seen []agent.Event
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatalf("waiting for %s after %+v: %v", typ, seen, err)
		}
		seen = append(seen, e)
		if e.Type == typ {
			return seen
		}
	}
}

func TestWSTurnMirrorsToOtherDeviceAndCancels(t *testing.T) {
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
	a, b := dial(), dial()
	for i := 0; i < 200; i++ {
		srv.Hub.mu.Lock()
		n := len(srv.Hub.subs)
		srv.Hub.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := wsjson.Write(ctx, a, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	// B never asked for anything, yet sees the streaming turn live.
	seen := readUntilType(t, ctx, b, "token_delta")
	if seen[0].Type != "turn_started" {
		t.Fatalf("first event on second device: %+v", seen)
	}
	foundUser := false
	for _, e := range seen {
		if e.Type == "user_message" && e.Text == "hello" {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatalf("second device never saw the prompt: %+v", seen)
	}
	// A device joining mid-stream gets the partial text replayed.
	c := dial()
	if err := wsjson.Write(ctx, c, clientMessage{Type: "session_watch", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	replay := readUntilType(t, ctx, c, "token_delta")
	if replay[0].Type != "turn_started" || replay[len(replay)-1].Text != "partial " {
		t.Fatalf("replay: %+v", replay)
	}
	// B cancels the turn A started.
	if err := wsjson.Write(ctx, b, clientMessage{Type: "turn_cancel", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	readUntilType(t, ctx, a, "turn_done")
	readUntilType(t, ctx, b, "turn_done")
}

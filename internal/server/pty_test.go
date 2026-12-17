package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

const ptyTestTimeout = 5 * time.Second

type fakePTYExecd struct {
	srv   *httptest.Server
	dials chan string
	mu    sync.Mutex
	conns []*websocket.Conn
}

func newFakePTYExecd(t *testing.T, serve func(id string, conn *websocket.Conn)) *fakePTYExecd {
	t.Helper()
	f := &fakePTYExecd{dials: make(chan string, 8)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pty/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		f.dials <- id
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, conn)
		f.mu.Unlock()
		serve(id, conn)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		f.mu.Lock()
		for _, c := range f.conns {
			c.CloseNow()
		}
		f.mu.Unlock()
		f.srv.Close()
	})
	return f
}

func (f *fakePTYExecd) dial(ctx context.Context, id string) (*websocket.Conn, error) {
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.srv.URL, "http")+"/pty/"+id, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	return conn, err
}

func echoPTY(closed chan string) func(string, *websocket.Conn) {
	return func(id string, conn *websocket.Conn) {
		defer conn.CloseNow()
		for {
			typ, data, err := conn.Read(context.Background())
			if err != nil {
				if closed != nil {
					closed <- id
				}
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
			switch typ {
			case websocket.MessageBinary:
				err = conn.Write(ctx, websocket.MessageBinary, append([]byte("echo:"), data...))
			case websocket.MessageText:
				err = conn.Write(ctx, websocket.MessageBinary, data)
			}
			cancel()
			if err != nil {
				if closed != nil {
					closed <- id
				}
				return
			}
		}
	}
}

func newPTYCoreServer(t *testing.T, pty func(context.Context, string) (*websocket.Conn, error)) *httptest.Server {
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
		Agent:       &agent.Agent{Store: st, LLM: &fakeLLM{}, Workspace: noWorkspace{}, Config: cfg},
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
		Hub:         NewHub(),
		PTY:         pty,
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type wsEvent struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Data string `json:"data"`
	Text string `json:"text"`
}

func dialBrowserWS(t *testing.T, ts *httptest.Server) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint(ts), &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func sendWS(t *testing.T, conn *websocket.Conn, v any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
	defer cancel()
	if err := wsjson.Write(ctx, conn, v); err != nil {
		t.Fatal(err)
	}
}

func readWS(t *testing.T, conn *websocket.Conn) wsEvent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
	defer cancel()
	var ev wsEvent
	if err := wsjson.Read(ctx, conn, &ev); err != nil {
		t.Fatalf("read: %v", err)
	}
	return ev
}

func waitDial(t *testing.T, f *fakePTYExecd) string {
	t.Helper()
	select {
	case id := <-f.dials:
		return id
	case <-time.After(ptyTestTimeout):
		t.Fatal("no pty dial")
		return ""
	}
}

func decodeData(t *testing.T, s string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPTYAttachInputOutputDetach(t *testing.T) {
	closed := make(chan string, 4)
	fake := newFakePTYExecd(t, echoPTY(closed))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	time.Sleep(100 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitDial(t, fake); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: base64.StdEncoding.EncodeToString([]byte("ls\n"))})
	ev := readWS(t, conn)
	if ev.Type != "pty_output" || ev.ID != "main" || decodeData(t, ev.Data) != "echo:ls\n" {
		t.Fatalf("%+v", ev)
	}

	sendWS(t, conn, clientMessage{Type: "pty_resize", ID: "main", Cols: 120, Rows: 40})
	ev = readWS(t, conn)
	if ev.Type != "pty_output" || decodeData(t, ev.Data) != `{"type":"resize","cols":120,"rows":40}` {
		t.Fatalf("%+v", ev)
	}

	sendWS(t, conn, clientMessage{Type: "pty_detach", ID: "main"})
	select {
	case id := <-closed:
		if id != "main" {
			t.Fatalf("closed %q", id)
		}
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd connection not closed on detach")
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	ev = readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "not attached") {
		t.Fatalf("%+v", ev)
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d, baseline %d", runtime.NumGoroutine(), baseline)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPTYExitEvent(t *testing.T) {
	fake := newFakePTYExecd(t, func(id string, conn *websocket.Conn) {
		ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
		conn.Write(ctx, websocket.MessageBinary, []byte("bye"))
		cancel()
		conn.Close(websocket.StatusNormalClosure, "session exited")
		conn.CloseNow()
	})
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	ev := readWS(t, conn)
	if ev.Type != "pty_output" || ev.ID != "main" || decodeData(t, ev.Data) != "bye" {
		t.Fatalf("%+v", ev)
	}
	ev = readWS(t, conn)
	if ev.Type != "pty_exit" || ev.ID != "main" {
		t.Fatalf("%+v", ev)
	}
}

func TestPTYRejectsInvalidIDs(t *testing.T) {
	fake := newFakePTYExecd(t, echoPTY(nil))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	ids := []string{"", "bad.id", "has space", strings.Repeat("a", 33), "a/b"}
	for _, id := range ids {
		sendWS(t, conn, clientMessage{Type: "pty_attach", ID: id})
		ev := readWS(t, conn)
		if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty id") {
			t.Fatalf("attach %q: %+v", id, ev)
		}
		sendWS(t, conn, clientMessage{Type: "pty_input", ID: id, Data: "eA=="})
		ev = readWS(t, conn)
		if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty id") {
			t.Fatalf("input %q: %+v", id, ev)
		}
		sendWS(t, conn, clientMessage{Type: "pty_resize", ID: id, Cols: 80, Rows: 24})
		ev = readWS(t, conn)
		if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty id") {
			t.Fatalf("resize %q: %+v", id, ev)
		}
		sendWS(t, conn, clientMessage{Type: "pty_detach", ID: id})
		ev = readWS(t, conn)
		if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty id") {
			t.Fatalf("detach %q: %+v", id, ev)
		}
	}
	select {
	case id := <-fake.dials:
		t.Fatalf("invalid id dialed: %q", id)
	default:
	}
}

func TestPTYInputAndResizeValidation(t *testing.T) {
	fake := newFakePTYExecd(t, echoPTY(nil))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitDial(t, fake); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	big := base64.StdEncoding.EncodeToString(make([]byte, maxPTYInputBytes+1))
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: big})
	ev := readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "too large") {
		t.Fatalf("%+v", ev)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "!!!"})
	ev = readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty input") {
		t.Fatalf("%+v", ev)
	}
	sendWS(t, conn, clientMessage{Type: "pty_resize", ID: "main", Cols: 0, Rows: 24})
	ev = readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "invalid pty size") {
		t.Fatalf("%+v", ev)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	ev = readWS(t, conn)
	if ev.Type != "pty_output" || decodeData(t, ev.Data) != "echo:x" {
		t.Fatalf("%+v", ev)
	}
}

func TestPTYRelayLimit(t *testing.T) {
	fake := newFakePTYExecd(t, echoPTY(nil))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "a"})
	if id := waitDial(t, fake); id != "a" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "b"})
	if id := waitDial(t, fake); id != "b" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "c"})
	ev := readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "too many") {
		t.Fatalf("%+v", ev)
	}
	select {
	case id := <-fake.dials:
		t.Fatalf("third relay dialed %q", id)
	default:
	}
	sendWS(t, conn, clientMessage{Type: "pty_detach", ID: "a"})
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "c"})
	if id := waitDial(t, fake); id != "c" {
		t.Fatalf("dialed %q", id)
	}
}

func TestPTYOversizedFrameClosesRelay(t *testing.T) {
	done := make(chan struct{}, 1)
	fake := newFakePTYExecd(t, func(id string, conn *websocket.Conn) {
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
		err := conn.Write(ctx, websocket.MessageBinary, make([]byte, maxPTYFrameBytes+1))
		cancel()
		if err != nil {
			done <- struct{}{}
			return
		}
		conn.Read(context.Background())
		done <- struct{}{}
	})
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	ev := readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "exceeded") {
		t.Fatalf("%+v", ev)
	}
	ev = readWS(t, conn)
	if ev.Type != "pty_exit" || ev.ID != "main" {
		t.Fatalf("%+v", ev)
	}
	select {
	case <-done:
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd connection not closed")
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	ev = readWS(t, conn)
	if ev.Type != "error" || !strings.Contains(ev.Text, "not attached") {
		t.Fatalf("%+v", ev)
	}
}

func TestPTYWSCloseStopsRelays(t *testing.T) {
	closed := make(chan string, 4)
	fake := newFakePTYExecd(t, echoPTY(closed))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitDial(t, fake); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: base64.StdEncoding.EncodeToString([]byte("x"))})
	ev := readWS(t, conn)
	if ev.Type != "pty_output" {
		t.Fatalf("%+v", ev)
	}
	if err := conn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case id := <-closed:
		if id != "main" {
			t.Fatalf("closed %q", id)
		}
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd connection not closed when browser left")
	}
}

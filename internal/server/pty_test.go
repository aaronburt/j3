package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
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

const (
	ptyTestTimeout = 5 * time.Second
	execdReadLimit = 128 << 10
)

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
		conn.SetReadLimit(execdReadLimit)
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
	return waitChan(t, f.dials, "pty dial")
}

func waitChan(t *testing.T, ch <-chan string, what string) string {
	t.Helper()
	select {
	case id := <-ch:
		return id
	case <-time.After(ptyTestTimeout):
		t.Fatal("no " + what)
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
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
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
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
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
	if id := waitChan(t, fake.dials, "pty dial"); id != "a" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "b"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "b" {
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
	if id := waitChan(t, fake.dials, "pty dial"); id != "c" {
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
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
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
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d, baseline %d", runtime.NumGoroutine(), baseline)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeAddr{}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

type pipePTYExecd struct {
	ln      *pipeListener
	srv     *http.Server
	dials   chan string
	closed  chan string
	release chan struct{}
	mu      sync.Mutex
	conns   []*websocket.Conn
	done    chan struct{}
}

func newPipePTYExecd(t *testing.T) *pipePTYExecd {
	t.Helper()
	f := &pipePTYExecd{
		ln:      newPipeListener(),
		dials:   make(chan string, 4),
		closed:  make(chan string, 4),
		release: make(chan struct{}),
		done:    make(chan struct{}),
	}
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
		select {
		case <-f.release:
		case <-f.done:
			conn.CloseNow()
			return
		}
		conn.Read(context.Background())
		f.closed <- id
		conn.CloseNow()
	})
	f.srv = &http.Server{Handler: mux}
	go f.srv.Serve(f.ln)
	t.Cleanup(func() {
		close(f.done)
		f.mu.Lock()
		for _, c := range f.conns {
			c.CloseNow()
		}
		f.mu.Unlock()
		f.srv.Close()
		f.ln.Close()
	})
	return f
}

func (f *pipePTYExecd) dial(ctx context.Context, id string) (*websocket.Conn, error) {
	clientConn, serverConn := net.Pipe()
	select {
	case f.ln.conns <- serverConn:
	case <-ctx.Done():
		clientConn.Close()
		serverConn.Close()
		return nil, ctx.Err()
	case <-f.ln.closed:
		clientConn.Close()
		serverConn.Close()
		return nil, net.ErrClosed
	}
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return clientConn, nil
		},
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: transport}
	conn, resp, err := websocket.Dial(ctx, "http://execd/pty/"+id, &websocket.DialOptions{HTTPClient: client})
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		clientConn.Close()
		return nil, err
	}
	return conn, nil
}

func TestPTYHungDialDoesNotBlockWS(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	ptyFn := func(ctx context.Context, id string) (*websocket.Conn, error) {
		once.Do(func() {
			close(started)
		})
		select {
		case <-release:
			return nil, errors.New("released")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	t.Cleanup(func() {
		close(release)
	})
	ts := newPTYCoreServer(t, ptyFn)
	client := loginClient(t, ts)
	sessID := createSession(t, client, ts)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	select {
	case <-started:
	case <-time.After(ptyTestTimeout):
		t.Fatal("pty dial not started")
	}
	start := time.Now()
	sendWS(t, conn, clientMessage{Type: "prompt_send", SessionID: sessID, Prompt: "hi"})
	for {
		ev := readWS(t, conn)
		if ev.Type == "turn_done" {
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("prompt took %v while pty dial hung", elapsed)
	}
	start = time.Now()
	sendWS(t, conn, clientMessage{Type: "pty_detach", ID: "main"})
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	for {
		ev := readWS(t, conn)
		if ev.Type == "error" {
			if !strings.Contains(ev.Text, "not attached") {
				t.Fatalf("%+v", ev)
			}
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("detach took %v while pty dial hung", elapsed)
	}
}

func TestPTYHungWriteDoesNotBlockWS(t *testing.T) {
	fake := newPipePTYExecd(t)
	ts := newPTYCoreServer(t, fake.dial)
	client := loginClient(t, ts)
	sessID := createSession(t, client, ts)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: base64.StdEncoding.EncodeToString([]byte("x"))})
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	sendWS(t, conn, clientMessage{Type: "prompt_send", SessionID: sessID, Prompt: "hi"})
	for {
		ev := readWS(t, conn)
		if ev.Type == "turn_done" {
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("prompt took %v while pty write hung", elapsed)
	}
	start = time.Now()
	sendWS(t, conn, clientMessage{Type: "pty_detach", ID: "main"})
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	for {
		ev := readWS(t, conn)
		if ev.Type == "error" {
			if !strings.Contains(ev.Text, "not attached") {
				t.Fatalf("%+v", ev)
			}
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("detach took %v while pty write hung", elapsed)
	}
	close(fake.release)
	select {
	case id := <-fake.closed:
		if id != "main" {
			t.Fatalf("closed %q", id)
		}
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd pipe connection not closed")
	}
}

func TestPTYInputQueueOverflowClosesRelay(t *testing.T) {
	fake := newPipePTYExecd(t)
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < ptyInputQueue+4; i++ {
		sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	}
	deadline := time.Now().Add(ptyTestTimeout)
	var sawOverflow bool
	for time.Now().Before(deadline) {
		ev := readWS(t, conn)
		if ev.Type == "error" && strings.Contains(ev.Text, "queue overflow") {
			sawOverflow = true
			break
		}
	}
	if !sawOverflow {
		t.Fatal("no queue overflow error")
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: "eA=="})
	for {
		ev := readWS(t, conn)
		if ev.Type == "error" {
			if !strings.Contains(ev.Text, "not attached") {
				t.Fatalf("%+v", ev)
			}
			break
		}
	}
	close(fake.release)
	select {
	case id := <-fake.closed:
		if id != "main" {
			t.Fatalf("closed %q", id)
		}
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd pipe connection not closed")
	}
}

func TestPTYInputBoundaryChunked(t *testing.T) {
	fake := newFakePTYExecd(t, echoPTY(nil))
	ts := newPTYCoreServer(t, fake.dial)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	payload := strings.Repeat("a", maxPTYInputBytes)
	encoded := base64.StdEncoding.EncodedLen(len(payload))
	if encoded+128 >= execdReadLimit {
		t.Fatalf("base64 input frame %d too large for execd limit", encoded)
	}
	sendWS(t, conn, clientMessage{Type: "pty_input", ID: "main", Data: base64.StdEncoding.EncodeToString([]byte(payload))})
	want := len("echo:") + len(payload)
	var got []byte
	for len(got) < want {
		ev := readWS(t, conn)
		if ev.Type != "pty_output" || ev.ID != "main" {
			t.Fatalf("%+v", ev)
		}
		chunk, err := base64.StdEncoding.DecodeString(ev.Data)
		if err != nil {
			t.Fatal(err)
		}
		if len(chunk) > ptyChunkBytes {
			t.Fatalf("chunk = %d, want <= %d", len(chunk), ptyChunkBytes)
		}
		got = append(got, chunk...)
	}
	if string(got) != "echo:"+payload {
		t.Fatalf("round trip mismatch: got %d bytes", len(got))
	}
}

func TestPTYOutputOverflowStopsRelay(t *testing.T) {
	frame := bytes.Repeat([]byte("a"), ptyChunkBytes)
	fake := newFakePTYExecd(t, func(id string, conn *websocket.Conn) {
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
		defer cancel()
		for i := 0; i < 256; i++ {
			if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
				return
			}
		}
	})
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()
	var mu sync.Mutex
	var events []any
	first := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	send := func(v any) error {
		if m, ok := v.(ptyMessage); ok && m.Type == "pty_output" {
			once.Do(func() {
				close(first)
				<-release
			})
		}
		mu.Lock()
		events = append(events, v)
		mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := newPTYHub(ctx, fake.dial, send)
	hub.attach("main")
	select {
	case <-first:
	case <-time.After(ptyTestTimeout):
		t.Fatal("no pty output")
	}
	deadline := time.Now().Add(4 * time.Second)
	for hub.lookup("main") != nil {
		if time.Now().After(deadline) {
			t.Fatal("relay not aborted on output overflow")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	hub.closeAll()
	mu.Lock()
	var gotError, gotExit bool
	for _, e := range events {
		switch m := e.(type) {
		case agent.Event:
			if m.Type == "error" && strings.Contains(m.Text, "overflow") {
				gotError = true
			}
		case ptyMessage:
			if m.Type == "pty_exit" && m.ID == "main" {
				gotExit = true
			}
		}
	}
	mu.Unlock()
	if !gotError || !gotExit {
		t.Fatal("missing overflow error or pty_exit")
	}
	deadline = time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d, baseline %d", runtime.NumGoroutine(), baseline)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPTYSendErrorStopsRelay(t *testing.T) {
	closed := make(chan string, 1)
	fake := newFakePTYExecd(t, func(id string, conn *websocket.Conn) {
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), ptyTestTimeout)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageBinary, []byte("hello")); err != nil {
			return
		}
		conn.Read(context.Background())
		closed <- id
	})
	var mu sync.Mutex
	var events []any
	send := func(v any) error {
		if m, ok := v.(ptyMessage); ok && m.Type == "pty_output" {
			return errors.New("write failed")
		}
		mu.Lock()
		events = append(events, v)
		mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := newPTYHub(ctx, fake.dial, send)
	hub.attach("main")
	select {
	case id := <-closed:
		if id != "main" {
			t.Fatalf("closed %q", id)
		}
	case <-time.After(ptyTestTimeout):
		t.Fatal("execd connection not closed on browser write error")
	}
	hub.closeAll()
	mu.Lock()
	defer mu.Unlock()
	for _, e := range events {
		if m, ok := e.(ptyMessage); ok && m.Type == "pty_exit" {
			t.Fatal("pty_exit sent after browser write error")
		}
	}
}

func TestPTYOutputFloodKeepsWSResponsive(t *testing.T) {
	frame := bytes.Repeat([]byte("z"), ptyChunkBytes)
	fake := newFakePTYExecd(t, func(id string, conn *websocket.Conn) {
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for i := 0; i < 1024; i++ {
			if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
				return
			}
		}
		conn.Close(websocket.StatusNormalClosure, "")
	})
	ts := newPTYCoreServer(t, fake.dial)
	client := loginClient(t, ts)
	sessID := createSession(t, client, ts)
	conn := dialBrowserWS(t, ts)
	sendWS(t, conn, clientMessage{Type: "pty_attach", ID: "main"})
	if id := waitChan(t, fake.dials, "pty dial"); id != "main" {
		t.Fatalf("dialed %q", id)
	}
	start := time.Now()
	sendWS(t, conn, clientMessage{Type: "prompt_send", SessionID: sessID, Prompt: "hi"})
	outputs := 0
	for {
		ev := readWS(t, conn)
		if ev.Type == "pty_output" {
			outputs++
			continue
		}
		if ev.Type == "turn_done" {
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("turn took %v during pty flood (%d outputs)", elapsed, outputs)
	}
}

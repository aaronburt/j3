package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newPTYTestServer(t *testing.T) (*httptest.Server, *daemon) {
	t.Helper()
	d := newDaemon()
	srv := httptest.NewServer(d.routes())
	t.Cleanup(func() {
		d.killAll()
		srv.Close()
	})
	return srv, d
}

func ptyURL(srv *httptest.Server, id string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/pty/" + id
}

func dialPTY(t *testing.T, srv *httptest.Server, id string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, ptyURL(srv, id), nil)
	if err != nil {
		body := ""
		if resp != nil && resp.Body != nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = string(b)
		}
		t.Fatalf("dial %s: %v %s", id, err, body)
	}
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	t.Cleanup(func() {
		conn.CloseNow()
	})
	return conn
}

func writePTY(t *testing.T, conn *websocket.Conn, s string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageBinary, []byte(s)); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readPTYUntil(t *testing.T, conn *websocket.Conn, want string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out []byte
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read waiting for %q: %v (got %q)", want, err, out)
		}
		if typ != websocket.MessageBinary {
			continue
		}
		out = append(out, data...)
		if strings.Contains(strings.ReplaceAll(string(out), "\r\n", "\n"), want) {
			return string(out)
		}
	}
}

func TestRingBuffer(t *testing.T) {
	big := make([]byte, 70<<10)
	for i := range big {
		big[i] = byte(i % 251)
	}
	r := newRingBuffer(ptyRingBytes)
	r.Write(big)
	if len(r.Bytes()) != ptyRingBytes {
		t.Fatalf("len = %d, want %d", len(r.Bytes()), ptyRingBytes)
	}
	if !bytes.Equal(r.Bytes(), big[len(big)-ptyRingBytes:]) {
		t.Fatal("ring buffer does not hold the tail of the input")
	}
	chunk := bytes.Repeat([]byte("x"), 1000)
	for i := 0; i < 200; i++ {
		r.Write(chunk)
		if len(r.Bytes()) > ptyRingBytes {
			t.Fatalf("len = %d exceeds %d", len(r.Bytes()), ptyRingBytes)
		}
	}
	if len(r.Bytes()) != ptyRingBytes {
		t.Fatalf("len = %d, want %d", len(r.Bytes()), ptyRingBytes)
	}

	small := newRingBuffer(10)
	small.Write([]byte("abcdef"))
	small.Write([]byte("ghijkl"))
	if got := string(small.Bytes()); got != "cdefghijkl" {
		t.Fatalf("got %q", got)
	}
	small.Write([]byte("0123456789X"))
	if got := string(small.Bytes()); got != "123456789X" {
		t.Fatalf("got %q", got)
	}
}

func waitPrompt(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out []byte
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read waiting for prompt: %v (got %q)", err, out)
		}
		if typ != websocket.MessageBinary {
			continue
		}
		out = append(out, data...)
		s := string(out)
		if strings.HasSuffix(s, "# ") || strings.HasSuffix(s, "$ ") {
			return
		}
	}
}

func TestPTYDefaultDir(t *testing.T) {
	dir := defaultPTYDir()
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("default pty dir %q is not a directory: %v", dir, err)
	}
	if info, err := os.Stat(defaultCwd); err == nil && info.IsDir() && dir != defaultCwd {
		t.Fatalf("default pty dir = %q, want %q when it exists", dir, defaultCwd)
	}
}

func TestPTYWorkingDirectory(t *testing.T) {
	srv, d := newPTYTestServer(t)
	dir := t.TempDir()
	d.ptys.dir = dir
	conn := dialPTY(t, srv, "cwd")
	waitPrompt(t, conn)
	writePTY(t, conn, "pwd -P\n")
	readPTYUntil(t, conn, dir)
}

func TestPTYLargeInputFrame(t *testing.T) {
	srv, _ := newPTYTestServer(t)
	conn := dialPTY(t, srv, "paste")
	waitPrompt(t, conn)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload := make([]byte, 64<<10)
	if err := conn.Write(ctx, websocket.MessageBinary, payload); err != nil {
		t.Fatalf("write large frame: %v", err)
	}
	writePTY(t, conn, "echo $((6*7))\n")
	readPTYUntil(t, conn, "42")
}

func TestPTYPlainGETDoesNotStartSession(t *testing.T) {
	srv, d := newPTYTestServer(t)
	resp, err := http.Get(srv.URL + "/pty/plain")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusUpgradeRequired)
	}
	if n := d.ptys.count(); n != 0 {
		t.Fatalf("active ptys = %d, want 0", n)
	}
	conn := dialPTY(t, srv, "plain")
	waitPrompt(t, conn)
	if n := d.ptys.count(); n != 1 {
		t.Fatalf("active ptys = %d, want 1", n)
	}
}

func TestPTYBackgroundChildDoesNotHoldSlot(t *testing.T) {
	srv, d := newPTYTestServer(t)
	conn := dialPTY(t, srv, "bg")
	waitPrompt(t, conn)
	writePTY(t, conn, "trap '' HUP\n")
	waitPrompt(t, conn)
	writePTY(t, conn, "sleep 2 &\n")
	waitPrompt(t, conn)
	writePTY(t, conn, "disown\n")
	waitPrompt(t, conn)
	writePTY(t, conn, "exit\n")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, _, err := conn.Read(ctx)
		if err != nil {
			if status := websocket.CloseStatus(err); status != websocket.StatusNormalClosure {
				t.Fatalf("close status = %v, err = %v", status, err)
			}
			break
		}
	}
	if n := d.ptys.count(); n != 0 {
		t.Fatalf("active ptys = %d, want 0", n)
	}
	conn2 := dialPTY(t, srv, "bg")
	waitPrompt(t, conn2)
	writePTY(t, conn2, "echo $((6*7))\n")
	readPTYUntil(t, conn2, "42")
}

func TestPTYAttachAndReconnect(t *testing.T) {
	srv, d := newPTYTestServer(t)
	conn := dialPTY(t, srv, "shell-1")
	if n := d.ptys.count(); n != 1 {
		t.Fatalf("active ptys = %d, want 1", n)
	}
	waitPrompt(t, conn)
	writePTY(t, conn, "export JAMMY_TEST=42\n")
	waitPrompt(t, conn)
	writePTY(t, conn, "echo $JAMMY_TEST\n")
	readPTYUntil(t, conn, "42")

	if err := conn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close: %v", err)
	}
	conn2 := dialPTY(t, srv, "shell-1")
	if n := d.ptys.count(); n != 1 {
		t.Fatalf("active ptys after reconnect = %d, want 1", n)
	}
	readPTYUntil(t, conn2, "42")
	writePTY(t, conn2, "echo $JAMMY_TEST\n")
	readPTYUntil(t, conn2, "42")
}

func TestPTYReplacesAttachment(t *testing.T) {
	srv, d := newPTYTestServer(t)
	conn := dialPTY(t, srv, "replace")
	waitPrompt(t, conn)
	conn2 := dialPTY(t, srv, "replace")
	if n := d.ptys.count(); n != 1 {
		t.Fatalf("active ptys = %d, want 1", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("expected previous connection to be closed")
	} else if status := websocket.CloseStatus(err); status != websocket.StatusNormalClosure {
		t.Fatalf("close status = %v, err = %v", status, err)
	}
	waitPrompt(t, conn2)
	writePTY(t, conn2, "echo $((6*7))\n")
	readPTYUntil(t, conn2, "42")
}

func TestPTYResize(t *testing.T) {
	srv, _ := newPTYTestServer(t)
	conn := dialPTY(t, srv, "resize")
	waitPrompt(t, conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatalf("resize: %v", err)
	}
	writePTY(t, conn, "stty size\n")
	readPTYUntil(t, conn, "40 120")
}

func TestPTYBadID(t *testing.T) {
	srv, _ := newPTYTestServer(t)
	for _, id := range []string{"bad.id", "has%20space", strings.Repeat("a", 33)} {
		resp, err := http.Get(srv.URL + "/pty/" + id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("id %q status = %d, want %d", id, resp.StatusCode, http.StatusBadRequest)
		}
	}
}

func TestPTYMaxSessions(t *testing.T) {
	srv, _ := newPTYTestServer(t)
	for i := 0; i < maxPTYSessions; i++ {
		dialPTY(t, srv, "s"+strconv.Itoa(i))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, ptyURL(srv, "s4"), nil)
	if err == nil {
		conn.CloseNow()
		t.Fatal("expected dial to fail with 429")
	}
	if resp == nil {
		t.Fatalf("no response: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusTooManyRequests)
	}
}

func TestPTYExitClosesConnection(t *testing.T) {
	srv, d := newPTYTestServer(t)
	conn := dialPTY(t, srv, "exit-test")
	waitPrompt(t, conn)
	writePTY(t, conn, "exit\n")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		_, _, err := conn.Read(ctx)
		if err != nil {
			if status := websocket.CloseStatus(err); status != websocket.StatusNormalClosure {
				t.Fatalf("close status = %v, err = %v", status, err)
			}
			break
		}
	}
	if n := d.ptys.count(); n != 0 {
		t.Fatalf("active ptys = %d, want 0", n)
	}
	conn2 := dialPTY(t, srv, "exit-test")
	waitPrompt(t, conn2)
	writePTY(t, conn2, "echo $((6*7))\n")
	readPTYUntil(t, conn2, "42")
}

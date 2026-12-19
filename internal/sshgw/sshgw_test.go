package sshgw

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type fake struct {
	url        string
	listCalls  atomic.Int32
	lastExec   atomic.Value // map[string]any
	execResult func() *mcp.CallToolResult
	logins     func() *mcp.CallToolResult
}

// newFake runs an MCP streamable HTTP server shaped like gossh-mcp, behind a
// bearer check.
func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{}
	f.logins = func() *mcp.CallToolResult {
		return mcp.NewToolResultStructured(map[string]any{"logins": []map[string]string{
			{"name": "web1", "description": "Web server"},
			{"name": "db1"},
		}}, "ignored")
	}
	f.execResult = func() *mcp.CallToolResult {
		return mcp.NewToolResultStructured(map[string]any{"stdout": "hi\n", "stderr": "", "exit_code": 0, "truncated": false, "timed_out": false, "queued_seconds": 0.1}, "ignored")
	}
	s := server.NewMCPServer("fake", "1")
	s.AddTool(mcp.NewTool("list_logins"), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		f.listCalls.Add(1)
		return f.logins(), nil
	})
	s.AddTool(mcp.NewTool("exec"), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		f.lastExec.Store(req.GetArguments())
		return f.execResult(), nil
	})
	inner := server.NewStreamableHTTPServer(s)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sekret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func TestLoginsAndCache(t *testing.T) {
	f := newFake(t)
	g := New(f.url, "sekret")
	got, err := g.Logins(context.Background())
	if err != nil || len(got) != 2 || got[0].Name != "web1" || got[0].Description != "Web server" {
		t.Fatalf("logins=%+v err=%v", got, err)
	}
	if _, err := g.Logins(context.Background()); err != nil || f.listCalls.Load() != 1 {
		t.Fatalf("second call should be cached, calls=%d err=%v", f.listCalls.Load(), err)
	}
	ok, err := g.HasLogin(context.Background(), "db1")
	if err != nil || !ok {
		t.Fatalf("db1: ok=%v err=%v", ok, err)
	}
	if ok, _ := g.HasLogin(context.Background(), "nope"); ok {
		t.Fatal("unknown login reported present")
	}
}

func TestWrongSecret(t *testing.T) {
	f := newFake(t)
	if _, err := New(f.url, "wrong").Logins(context.Background()); err == nil {
		t.Fatal("expected auth failure")
	}
	if _, err := New(f.url, "wrong").Exec(context.Background(), "web1", "id", 5); err == nil {
		t.Fatal("expected auth failure")
	}
}

func TestUnreachable(t *testing.T) {
	f := newFake(t)
	url := f.url
	g := New(url, "sekret")
	// Close the server by pointing at a dead port.
	g.url = "http://127.0.0.1:1/"
	if _, err := g.Logins(context.Background()); err == nil || !strings.Contains(err.Error(), "ssh gateway") {
		t.Fatalf("err=%v", err)
	}
}

func TestExecPassesArgsAndDecodes(t *testing.T) {
	f := newFake(t)
	g := New(f.url, "sekret")
	res, err := g.Exec(context.Background(), "web1", "uptime", 30)
	if err != nil || res.Stdout != "hi\n" || res.ExitCode != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	args := f.lastExec.Load().(map[string]any)
	if args["login"] != "web1" || args["command"] != "uptime" || args["timeout_seconds"] != float64(30) {
		t.Fatalf("args=%v", args)
	}
	if _, err := g.Exec(context.Background(), "web1", "uptime", 99999); err != nil {
		t.Fatal(err)
	}
	if got := f.lastExec.Load().(map[string]any)["timeout_seconds"]; got != float64(MaxTimeout) {
		t.Fatalf("timeout not capped: %v", got)
	}
	if _, err := g.Exec(context.Background(), "web1", "uptime", 0); err != nil {
		t.Fatal(err)
	}
	if _, set := f.lastExec.Load().(map[string]any)["timeout_seconds"]; set {
		t.Fatal("zero timeout should be left to the gateway default")
	}
}

func TestExecTextFallbackAndTimeout(t *testing.T) {
	f := newFake(t)
	f.execResult = func() *mcp.CallToolResult {
		return mcp.NewToolResultText(`{"stdout":"partial","exit_code":4294967295,"timed_out":true}`)
	}
	res, err := New(f.url, "sekret").Exec(context.Background(), "web1", "sleep 99", 1)
	if err != nil || !res.TimedOut || res.ExitCode != -1 || res.Stdout != "partial" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestExecToolErrorAndMalformed(t *testing.T) {
	f := newFake(t)
	g := New(f.url, "sekret")
	f.execResult = func() *mcp.CallToolResult { return mcp.NewToolResultError(`unknown login "x"`) }
	if _, err := g.Exec(context.Background(), "x", "id", 5); err == nil || !strings.Contains(err.Error(), "unknown login") {
		t.Fatalf("err=%v", err)
	}
	f.execResult = func() *mcp.CallToolResult { return mcp.NewToolResultText("not json") }
	if _, err := g.Exec(context.Background(), "web1", "id", 5); err == nil {
		t.Fatal("expected malformed output error")
	}
}

func TestOutputIsCapped(t *testing.T) {
	f := newFake(t)
	huge := strings.Repeat("é", maxStream)
	f.execResult = func() *mcp.CallToolResult {
		return mcp.NewToolResultStructured(map[string]any{"stdout": huge, "exit_code": 0}, "x")
	}
	res, err := New(f.url, "sekret").Exec(context.Background(), "web1", "yes", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) > maxStream+4 {
		t.Fatalf("stdout not capped: %d", len(res.Stdout))
	}
}

func TestLoginsAreSanitised(t *testing.T) {
	f := newFake(t)
	f.logins = func() *mcp.CallToolResult {
		var l []map[string]string
		l = append(l, map[string]string{"name": "", "description": "no name"})
		l = append(l, map[string]string{"name": strings.Repeat("a", 1000)})
		l = append(l, map[string]string{"name": "ok", "description": strings.Repeat("d", 1000)})
		return mcp.NewToolResultStructured(map[string]any{"logins": l}, "x")
	}
	got, err := New(f.url, "sekret").Logins(context.Background())
	if err != nil || len(got) != 1 || got[0].Name != "ok" || len(got[0].Description) > maxDesc+4 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

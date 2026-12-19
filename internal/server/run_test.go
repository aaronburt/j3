package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/ipc"
)

type runWorkspace struct {
	noWorkspace
	got ipc.ExecRequest
}

func (w *runWorkspace) ExecStream(_ context.Context, req ipc.ExecRequest, on func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	w.got = req
	on(ipc.ExecChunk{Stream: "stdout", Data: "hello world\n"})
	code := 0
	return ipc.ExecChunk{Stream: "exit", ExitCode: &code}, nil
}

func TestRunCode(t *testing.T) {
	ws := &runWorkspace{}
	s := &Server{Agent: &agent.Agent{Workspace: ws}}
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.runCode(rec, httptest.NewRequest(http.MethodPost, "/api/run", strings.NewReader(body)))
		return rec
	}
	rec := post(`{"lang":"python","code":"print('hello world')"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello world") {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	if ws.got.Env["JAMMY_CODE"] != "print('hello world')" || strings.Contains(ws.got.Command, "print") {
		t.Fatalf("code must travel via env, got %+v", ws.got)
	}
	if rec := post(`{"lang":"ruby","code":"puts 1"}`); rec.Code != 400 {
		t.Fatalf("unsupported lang: %d", rec.Code)
	}
	if rec := post(`{"lang":"python","code":"  "}`); rec.Code != 400 {
		t.Fatalf("empty code: %d", rec.Code)
	}
}

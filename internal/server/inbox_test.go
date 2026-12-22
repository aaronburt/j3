package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

func TestSendNotification(t *testing.T) {
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/topic", http.StatusTemporaryRedirect)
			return
		}
		got = r
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	cfg := config.NotifyConfig{URL: srv.URL + "/topic", Token: "tk", PublicURL: "https://jammy.example/"}
	if err := sendNotification(context.Background(), cfg, "Title", "body", "approvals"); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("Authorization") != "Bearer tk" || got.Header.Get("Title") != "Title" || got.Header.Get("Click") != "https://jammy.example/#approvals" || string(body) != "body" {
		t.Fatalf("%v %q", got.Header, body)
	}
	got = nil
	cfg.URL = srv.URL + "/redirect"
	if err := sendNotification(context.Background(), cfg, "t", "b", ""); err == nil || got != nil {
		t.Fatal("redirect must not be followed")
	}
}

func TestScheduledRunWaitsForInbox(t *testing.T) {
	l := &approvalLLM{turns: []llm.Turn{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "memory_append", Arguments: `{"text":"kept"}`}}},
		{Text: "saved it"},
	}}
	ts, ag := approvalServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	s := &Server{Store: ag.Store, Agent: ag, Config: ag.Config, Hub: NewHub()}

	done := make(chan error, 1)
	go func() {
		done <- s.RunScheduled(context.Background(), id, "go", 5, func(agent.Event) {})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(s.inbox.list()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no approval reached the inbox")
		}
		time.Sleep(10 * time.Millisecond)
	}
	item := s.inbox.list()[0]
	if mem, _ := ag.Brain.Memory(); mem != "" {
		t.Fatalf("ran before approval: %q", mem)
	}

	reply := func(id, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/approvals/"+id, strings.NewReader(body))
		req.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.replyApproval(w, req)
		return w.Code
	}
	if code := reply(item.ID, `{}`); code != http.StatusBadRequest {
		t.Fatalf("missing decision: %d", code)
	}
	if code := reply(item.ID, `{"approve":true}`); code != http.StatusNoContent {
		t.Fatalf("approve: %d", code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not finish")
	}
	if mem, _ := ag.Brain.Memory(); !strings.Contains(mem, "kept") {
		t.Fatalf("memory %q", mem)
	}
	if len(s.inbox.list()) != 0 || reply(item.ID, `{"approve":true}`) != http.StatusNotFound {
		t.Fatal("request should be gone")
	}

}

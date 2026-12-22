package server

import (
	"context"
	"testing"

	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/store"
)

func TestDeliverScheduledPostsToOriginChat(t *testing.T) {
	ts, ag := approvalServer(t, &approvalLLM{})
	client := loginClient(t, ts)
	chat := createSession(t, client, ts)
	s := &Server{Store: ag.Store, Agent: ag, Config: ag.Config, Hub: NewHub()}
	job := store.CronJob{Name: "n", SessionID: chat}

	// Nothing to report: the chat is left alone.
	s.DeliverScheduled(context.Background(), cron.Result{Job: job, SessionID: "run", Status: "ok"})
	s.DeliverScheduled(context.Background(), cron.Result{Job: job, SessionID: "run", Report: "fare dropped", Status: "ok"})
	msgs, err := ag.Store.Messages(context.Background(), chat, 0)
	if err != nil || len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Text != "fare dropped" {
		t.Fatalf("messages %+v %v", msgs, err)
	}
}

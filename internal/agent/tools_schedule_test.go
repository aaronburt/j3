package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

type fakeScheduler struct{ reloads int }

func (f *fakeScheduler) Validate(s string) error {
	if len(strings.Fields(s)) != 5 {
		return errors.New("want five fields")
	}
	return nil
}
func (f *fakeScheduler) Reload(context.Context) error { f.reloads++; return nil }

func TestScheduleTools(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, s := range []store.Session{{ID: "chat", Title: "Flights", Provider: "p", Model: "m"}, {ID: "run", Title: "[cron] x", Provider: "p", Model: "m"}} {
		if err := st.CreateSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	sched := &fakeScheduler{}
	a := &Agent{Store: st, Scheduler: sched}
	call := func(session, name, args string) string {
		return a.RunTool(withSession(ctx, session), name, args, "")
	}

	if out := call("chat", "schedule_create", `{"name":"n","schedule":"nope","prompt":"p"}`); !strings.HasPrefix(out, "error:") {
		t.Fatal(out)
	}
	call("chat", "schedule_create", `{"name":"fares","schedule":"0 9 * * *","prompt":"check fares","once":true}`)
	call("run", "schedule_create", `{"name":"nested","schedule":"0 9 * * *","prompt":"p"}`)
	jobs, err := st.ListCrons(ctx)
	if err != nil || len(jobs) != 2 || sched.reloads != 2 {
		t.Fatalf("jobs %+v reloads %d err %v", jobs, sched.reloads, err)
	}
	if jobs[0].SessionID != "chat" || !jobs[0].RunOnce || !jobs[0].Enabled {
		t.Fatalf("job from a chat: %+v", jobs[0])
	}
	if jobs[1].SessionID != "" {
		t.Fatalf("a job made by a run reports nowhere: %+v", jobs[1])
	}
	call("chat", "schedule_delete", `{"id":"`+jobs[0].ID+`"}`)
	if left, _ := st.ListCrons(ctx); len(left) != 1 {
		t.Fatalf("left %+v", left)
	}
}

func TestScheduleCreateAsksByDefault(t *testing.T) {
	for _, name := range []string{"schedule_create", "schedule_delete"} {
		if got := (&config.RuntimeConfig{}).Policy(name); got != "ask" {
			t.Fatalf("%s policy %q", name, got)
		}
	}
}

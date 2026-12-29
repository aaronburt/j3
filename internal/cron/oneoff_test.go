package cron

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/store"
)

func oneOff(t *testing.T, st *store.Store, due time.Time) {
	t.Helper()
	j := job("once")
	j.RunOnce = true
	if err := st.SaveCron(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCronDue(context.Background(), j.ID, due.Unix()); err != nil {
		t.Fatal(err)
	}
}

func startScheduler(t *testing.T, st *store.Store, r Runner) (*Scheduler, chan Result) {
	t.Helper()
	s := New(st, r, holder("p", "m"), nil)
	results := make(chan Result, 4)
	s.Deliver = func(_ context.Context, res Result) { results <- res }
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, results
}

func receive[T any](t *testing.T, ch chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func TestOneOffSurvivesRestartOnce(t *testing.T) {
	st := openStore(t)
	oneOff(t, st, time.Now().Add(-time.Hour))
	prompts := make(chan string, 4)
	hang := &fakeRunner{fn: func(ctx context.Context, _, prompt string, _ int, _ func(agent.Event)) error {
		prompts <- prompt
		<-ctx.Done()
		return ctx.Err()
	}}
	// Missed while core was down, then cut off twice.
	for attempt := range 2 {
		s, _ := startScheduler(t, st, hang)
		prompt := receive(t, prompts)
		if retried := strings.Contains(prompt, "cut off by a restart"); retried != (attempt == 1) {
			t.Fatalf("attempt %d prompt %q", attempt, prompt)
		}
		s.Stop()
		if !getCron(t, st, "once").Enabled {
			t.Fatal("job disabled by a restart")
		}
	}
	_, results := startScheduler(t, st, hang)
	if res := receive(t, results); !strings.Contains(res.Status, "not run again") {
		t.Fatalf("status %q", res.Status)
	}
	if getCron(t, st, "once").Enabled || len(prompts) != 0 {
		t.Fatal("job ran a third time")
	}
}

func TestOneOffDisabledAfterRun(t *testing.T) {
	st := openStore(t)
	oneOff(t, st, time.Now().Add(-time.Minute))
	ran := make(chan struct{}, 4)
	_, results := startScheduler(t, st, &fakeRunner{fn: func(context.Context, string, string, int, func(agent.Event)) error {
		ran <- struct{}{}
		return nil
	}})
	receive(t, results)
	if getCron(t, st, "once").Enabled || len(ran) != 1 {
		t.Fatalf("enabled or ran %d times", len(ran))
	}
}

func TestOneOffDueTime(t *testing.T) {
	st := openStore(t)
	j := job("once")
	j.RunOnce = true
	if err := st.SaveCron(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	startScheduler(t, st, &fakeRunner{})
	if due := getCron(t, st, "once").DueAt; due <= time.Now().Unix() {
		t.Fatalf("due %d", due)
	}
	// A new time replaces the old due time.
	j.Schedule = "0 10 * * *"
	if err := st.SaveCron(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if due := getCron(t, st, "once").DueAt; due != 0 {
		t.Fatalf("stale due %d", due)
	}
}

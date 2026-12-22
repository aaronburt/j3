package cron

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/store"
)

type fakeCheckins struct {
	agent *agent.Agent
	busy  bool
	fn    func(ctx context.Context, sessionID, prompt string, emit func(agent.Event)) error
}

func (f *fakeCheckins) BeginScheduled(sessionID string) (*agent.TurnHandle, error) {
	if f.busy {
		return nil, agent.ErrTurnAlreadyRunning
	}
	return f.agent.BeginTurn(sessionID)
}

func (f *fakeCheckins) RunScheduledTurn(ctx context.Context, handle *agent.TurnHandle, sessionID, prompt string, _ int, emit func(agent.Event)) error {
	defer handle.Release()
	return f.fn(ctx, sessionID, prompt, emit)
}

// goalHarness is a Goals scheduler whose check-ins write reply into the chat.
func goalHarness(t *testing.T, reply string) (*Goals, *fakeCheckins, *store.Store, chan Checkin) {
	t.Helper()
	st := openStore(t)
	f := &fakeCheckins{agent: &agent.Agent{}}
	f.fn = func(ctx context.Context, sessionID, _ string, _ func(agent.Event)) error {
		_, err := st.AddMessage(ctx, store.Message{SessionID: sessionID, Role: "assistant", Text: reply})
		return err
	}
	g := NewGoals(st, f, holder("p", "m"), nil)
	g.interval = time.Hour
	delivered := make(chan Checkin, 4)
	g.Deliver = func(c Checkin) { delivered <- c }
	return g, f, st, delivered
}

func dueGoal(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	if err := st.CreateSession(ctx, store.Session{ID: "s", Title: "Goal: T", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).UTC()
	if err := st.CreateGoal(ctx, store.Goal{ID: "g", Title: "T", Objective: "Learn Go", Schedule: "0 9 * * *", Status: store.GoalActive, SessionID: "s", NextCheckAt: &past}); err != nil {
		t.Fatal(err)
	}
}

func startGoals(t *testing.T, g *Goals) {
	t.Helper()
	g.Start(context.Background())
	t.Cleanup(g.Stop)
}

func wait(t *testing.T, ch chan Checkin) Checkin {
	t.Helper()
	select {
	case c := <-ch:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no check-in delivered")
		return Checkin{}
	}
}

func TestDueGoalRunsOnceAndIsRescheduled(t *testing.T) {
	g, f, st, delivered := goalHarness(t, "made progress")
	dueGoal(t, st)
	var prompt string
	inner := f.fn
	f.fn = func(ctx context.Context, sessionID, p string, emit func(agent.Event)) error {
		prompt = p
		return inner(ctx, sessionID, p, emit)
	}
	startGoals(t, g)
	got := wait(t, delivered)
	if got.Status != "ok" || got.Report != "made progress" || !strings.Contains(prompt, "Learn Go") {
		t.Fatalf("%+v %q", got, prompt)
	}
	goal, err := st.GetGoal(context.Background(), "g")
	if err != nil {
		t.Fatal(err)
	}
	if goal.LastCheckStatus != "ok" || goal.LastCheckAt == nil || goal.NextCheckAt == nil || !goal.NextCheckAt.After(time.Now()) {
		t.Fatalf("%+v", goal)
	}
	g.RunDue()
	select {
	case c := <-delivered:
		t.Fatalf("ran again: %+v", c)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestNothingToReportStaysQuiet(t *testing.T) {
	g, _, st, delivered := goalHarness(t, agent.NothingToReport)
	dueGoal(t, st)
	startGoals(t, g)
	if got := wait(t, delivered); got.Report != "" || got.Status != "ok" {
		t.Fatalf("%+v", got)
	}
}

func TestBusyChatKeepsTheCheckinDue(t *testing.T) {
	g, f, st, _ := goalHarness(t, "x")
	dueGoal(t, st)
	f.busy = true
	startGoals(t, g)
	if err := g.CheckNow("g"); !errors.Is(err, agent.ErrTurnAlreadyRunning) {
		t.Fatalf("err %v", err)
	}
	goal, _ := st.GetGoal(context.Background(), "g")
	if goal.LastCheckAt != nil || !goal.NextCheckAt.Before(time.Now()) {
		t.Fatalf("%+v", goal)
	}
	if err := g.CheckNow("missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func TestCheckinTimeLimitExcludesApprovalWaits(t *testing.T) {
	g, f, st, delivered := goalHarness(t, "x")
	dueGoal(t, st)
	g.timeout = 150 * time.Millisecond
	f.fn = func(ctx context.Context, _, _ string, emit func(agent.Event)) error {
		emit(agent.Event{Type: "approval_required"})
		time.Sleep(300 * time.Millisecond)
		if ctx.Err() != nil {
			return errors.New("cancelled while waiting for the user")
		}
		emit(agent.Event{Type: "approval_resolved"})
		<-ctx.Done()
		return ctx.Err()
	}
	startGoals(t, g)
	if got := wait(t, delivered); got.Status != "error: context deadline exceeded" {
		t.Fatalf("status %q", got.Status)
	}
}

func TestDeletedGoalChatIsReplaced(t *testing.T) {
	g, _, st, delivered := goalHarness(t, "back again")
	dueGoal(t, st)
	if err := st.DeleteSession(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	startGoals(t, g)
	got := wait(t, delivered)
	if got.Goal.SessionID == "s" || got.Report != "back again" {
		t.Fatalf("%+v", got)
	}
	if sess, err := st.GetSession(context.Background(), got.Goal.SessionID); err != nil || sess.Title != "Goal: T" {
		t.Fatalf("%v %+v", err, sess)
	}
}

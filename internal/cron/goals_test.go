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

// countRuns makes check-ins count themselves and then change the goal the way
// goal_progress would.
func countRuns(f *fakeCheckins, st *store.Store, change func(g *store.Goal)) chan struct{} {
	runs := make(chan struct{}, 8)
	f.fn = func(ctx context.Context, _, _ string, _ func(agent.Event)) error {
		runs <- struct{}{}
		_, err := st.MutateGoal(ctx, "g", func(g *store.Goal) (string, error) {
			change(g)
			return "", nil
		})
		return err
	}
	return runs
}

// beatGoal saves an active goal with two open steps whose schedule is not due,
// and starts the scheduler with the heartbeat off so that tests call Beat.
func beatGoal(t *testing.T, g *Goals, st *store.Store, resume *time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := st.CreateSession(ctx, store.Session{ID: "s", Title: "Goal: T", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(24 * time.Hour).UTC()
	if err := st.CreateGoal(ctx, store.Goal{ID: "g", Title: "T", Objective: "O", Schedule: "0 9 * * *", Status: store.GoalActive, SessionID: "s",
		NextCheckAt: &later, ResumeAt: resume, Plan: []store.GoalStep{{Text: "one"}, {Text: "two"}}}); err != nil {
		t.Fatal(err)
	}
	off := 0
	rc := *g.cfg.Load()
	rc.HeartbeatMinutes = &off
	g.cfg.Store(&rc)
	startGoals(t, g)
}

// beat runs one heartbeat and reports whether it started a check-in, waiting
// for that check-in to end.
func beat(t *testing.T, g *Goals, runs chan struct{}, delivered chan Checkin) bool {
	t.Helper()
	g.Beat()
	g.mu.Lock()
	started := len(g.running) > 0
	g.mu.Unlock()
	if !started && len(runs) == 0 {
		return false
	}
	<-runs
	wait(t, delivered)
	for {
		g.mu.Lock()
		n := len(g.running)
		g.mu.Unlock()
		if n == 0 {
			return true
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHeartbeatFollowsTheStateACheckinEndedIn(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	setState := func(state string, at *time.Time) func(*store.Goal) {
		return func(g *store.Goal) { g.State, g.ResumeAt = state, at }
	}
	soon, past := now.Add(time.Hour), now.Add(-time.Minute)
	for name, tc := range map[string]struct {
		change func(*store.Goal)
		again  bool
	}{
		"continue":            {setState(store.StateContinue, &past), true},
		"waiting, time is up": {setState(store.StateWaiting, &past), true},
		"waiting, not yet":    {setState(store.StateWaiting, &soon), false},
		"waiting on schedule": {setState(store.StateWaiting, nil), false},
		"needs the user":      {func(g *store.Goal) { g.State, g.Question = store.StateNeedsUser, "Which?" }, false},
		"no state, step done": {func(g *store.Goal) { g.Plan[0].Done = true }, true},
		"no state, no step":   {func(*store.Goal) {}, false},
		"every step done": {func(g *store.Goal) {
			g.State, g.ResumeAt = store.StateContinue, &past
			g.Plan[0].Done, g.Plan[1].Done = true, true
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, f, st, delivered := goalHarness(t, "")
			runs := countRuns(f, st, tc.change)
			beatGoal(t, g, st, &past)
			if !beat(t, g, runs, delivered) {
				t.Fatal("the first beat did nothing")
			}
			if got := beat(t, g, runs, delivered); got != tc.again {
				goal, _ := st.GetGoal(ctx, "g")
				t.Fatalf("second beat ran: %v, want %v; %+v", got, tc.again, goal)
			}
		})
	}
}

func TestHeartbeatCallsNothingWhenThereIsNothingToDo(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	for name, edit := range map[string]func(*store.Goal){
		"paused": func(g *store.Goal) { g.Status = store.GoalPaused },
		"waits for time": func(g *store.Goal) {
			at := time.Now().Add(time.Hour).UTC()
			g.State, g.ResumeAt = store.StateWaiting, &at
		},
		"no resume time": func(g *store.Goal) { g.ResumeAt = nil },
	} {
		t.Run(name, func(t *testing.T) {
			g, f, st, delivered := goalHarness(t, "")
			runs := countRuns(f, st, func(*store.Goal) {})
			beatGoal(t, g, st, &past)
			if _, err := st.MutateGoal(context.Background(), "g", func(x *store.Goal) (string, error) { edit(x); return "", nil }); err != nil {
				t.Fatal(err)
			}
			if beat(t, g, runs, delivered) {
				t.Fatal("ran")
			}
		})
	}
}

func TestWakeStartsOnlyWhatCanGoOnNow(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	runs := countRuns(f, st, func(g *store.Goal) { g.State, g.Question = store.StateNeedsUser, "Which?" })
	// Neither a schedule nor the heartbeat is needed.
	beatGoal(t, g, st, &past)
	if _, err := st.MutateGoal(context.Background(), "g", func(x *store.Goal) (string, error) { x.Schedule, x.NextCheckAt = "", nil; return "", nil }); err != nil {
		t.Fatal(err)
	}
	g.Wake("another")
	if len(runs) != 0 {
		t.Fatal("woke a different goal")
	}
	g.Wake("g")
	<-runs
	wait(t, delivered)
	for ; ; time.Sleep(time.Millisecond) {
		g.mu.Lock()
		n := len(g.running)
		g.mu.Unlock()
		if n == 0 {
			break
		}
	}
	g.Wake("g")
	if len(runs) != 0 {
		t.Fatal("woke a goal that waits for the user")
	}
}

func TestFinishedPlanAsksWhetherTheGoalIsDone(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	countRuns(f, st, func(g *store.Goal) { g.Plan[0].Done, g.Plan[1].Done = true, true })
	beatGoal(t, g, st, &past)
	g.Beat()
	if got := wait(t, delivered).Goal; got.State != store.StateNeedsUser || got.Question != finishedQuestion || got.ResumeAt != nil {
		t.Fatalf("%+v", got)
	}
}

func TestAnsweringAQuestionLetsTheHeartbeatGoOn(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	runs := countRuns(f, st, func(g *store.Goal) { g.State, g.Question = store.StateNeedsUser, "Which?" })
	beatGoal(t, g, st, &past)
	if !beat(t, g, runs, delivered) || beat(t, g, runs, delivered) {
		t.Fatal("want one check-in, then none until the answer")
	}
	if err := st.ClearGoalQuestion(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	if !beat(t, g, runs, delivered) {
		t.Fatal("the answer did not wake the goal")
	}
}

func TestContinuingWithoutProgressAsksTheUser(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	runs := countRuns(f, st, func(g *store.Goal) { g.State, g.ResumeAt = store.StateContinue, &past })
	beatGoal(t, g, st, &past)
	if !beat(t, g, runs, delivered) || !beat(t, g, runs, delivered) || beat(t, g, runs, delivered) {
		t.Fatal("want two check-ins and then none")
	}
	goal, _ := st.GetGoal(context.Background(), "g")
	if goal.State != store.StateNeedsUser || goal.Question == "" {
		t.Fatalf("%+v", goal)
	}
}

func TestFailedCheckinIsRetriedOnce(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	runs := make(chan struct{}, 8)
	f.fn = func(context.Context, string, string, func(agent.Event)) error {
		runs <- struct{}{}
		return errors.New("provider down")
	}
	beatGoal(t, g, st, &past)
	if !beat(t, g, runs, delivered) || !beat(t, g, runs, delivered) || beat(t, g, runs, delivered) {
		t.Fatal("want one retry and then none")
	}
}

func TestStoppedCheckinIsNotResumedButAnInterruptedOneIs(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, _, st, _ := goalHarness(t, "")
	beatGoal(t, g, st, &past)
	ctx := context.Background()
	before, _ := st.GetGoal(ctx, "g")
	g.settle(before, statusCancelled)
	if goal, _ := st.GetGoal(ctx, "g"); goal.ResumeAt != nil {
		t.Fatalf("resumed after Stop: %+v", goal)
	}
	// A core that was killed leaves the status at running.
	if _, err := st.MutateGoal(ctx, "g", func(x *store.Goal) (string, error) { x.LastCheckStatus = "running"; return "", nil }); err != nil {
		t.Fatal(err)
	}
	g.recoverInterrupted(ctx)
	if goal, _ := st.GetGoal(ctx, "g"); goal.ResumeAt == nil || goal.LastCheckStatus != statusInterrupted {
		t.Fatalf("not resumed after a restart: %+v", goal)
	}
}

func TestHeartbeatSettingStartsWork(t *testing.T) {
	past := time.Now().Add(-time.Minute).UTC()
	g, f, st, delivered := goalHarness(t, "")
	runs := countRuns(f, st, func(*store.Goal) {})
	g.interval = 5 * time.Millisecond
	beatGoal(t, g, st, &past)
	time.Sleep(50 * time.Millisecond)
	if len(runs) != 0 {
		t.Fatal("ran while the heartbeat was off")
	}
	rc := *g.cfg.Load()
	rc.HeartbeatMinutes = nil
	g.cfg.Store(&rc)
	wait(t, delivered)
}

func TestCheckinAlwaysLeavesASummary(t *testing.T) {
	ctx := context.Background()
	own := func(st *store.Store, summary string) {
		_, err := st.RecordGoal(ctx, "g", func(g *store.Goal) (store.GoalNote, error) {
			return store.GoalNote{Note: "did it", Summary: summary, CheckinAt: g.LastCheckAt}, nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	for name, tc := range map[string]struct {
		reply, private string
		during         func(st *store.Store)
		notes          int
		note, summary  string
	}{
		"from the report":         {"## Found **two** shops\n\nBoth have it.", "", nil, 1, "Found two shops", "## Found **two** shops\n\nBoth have it."},
		"after a plain note":      {"Two shops have it.", "", func(st *store.Store) { own(st, "") }, 2, "Two shops have it.", "Two shops have it."},
		"nothing new":             {agent.NothingToReport, "", nil, 1, "Checked in. Nothing new to report.", ""},
		"the model wrote its own": {"Report.", "", func(st *store.Store) { own(st, "Mine.") }, 1, "did it", "Mine."},
		"private figures":         {"You are at 82kg.", "Weighs 82 kg", nil, 1, "Checked in. The report is in the chat.", ""},
	} {
		t.Run(name, func(t *testing.T) {
			g, f, st, delivered := goalHarness(t, tc.reply)
			dueGoal(t, st)
			if _, err := st.MutateGoal(ctx, "g", func(g *store.Goal) (string, error) { g.PrivateDetails = tc.private; return "", nil }); err != nil {
				t.Fatal(err)
			}
			inner := f.fn
			f.fn = func(ctx context.Context, id, p string, emit func(agent.Event)) error {
				if tc.during != nil {
					tc.during(st)
				}
				return inner(ctx, id, p, emit)
			}
			startGoals(t, g)
			got := wait(t, delivered)
			notes, err := st.GoalNotes(ctx, "g", 10)
			if err != nil || len(notes) != tc.notes {
				t.Fatalf("%v %+v", err, notes)
			}
			last := notes[len(notes)-1]
			if last.Note != tc.note || last.Summary != tc.summary || last.CheckinAt == nil || !last.CheckinAt.Equal(*got.Goal.LastCheckAt) {
				t.Fatalf("%+v", last)
			}
		})
	}
}

func TestCheckinWithoutAStateDoesNotStopInSilence(t *testing.T) {
	past, soon := time.Now().Add(-time.Minute).UTC(), time.Now().Add(time.Hour).UTC()
	for name, tc := range map[string]struct {
		before   func(*store.Goal)
		state    string
		question string
		resumes  bool
	}{
		"nothing agreed before":  {func(*store.Goal) {}, store.StateNeedsUser, stuckQuestion, false},
		"a question still open":  {func(g *store.Goal) { g.State, g.Question = store.StateNeedsUser, "Which?" }, store.StateNeedsUser, "Which?", false},
		"waiting until later":    {func(g *store.Goal) { g.State, g.ResumeAt = store.StateWaiting, &soon }, store.StateWaiting, "", true},
		"waiting, time now past": {func(g *store.Goal) { g.State, g.ResumeAt = store.StateWaiting, &past }, store.StateWaiting, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			g, _, st, delivered := goalHarness(t, agent.NothingToReport)
			beatGoal(t, g, st, nil)
			if _, err := st.MutateGoal(context.Background(), "g", func(x *store.Goal) (string, error) { tc.before(x); return "", nil }); err != nil {
				t.Fatal(err)
			}
			if err := g.CheckNow("g"); err != nil {
				t.Fatal(err)
			}
			got := wait(t, delivered).Goal
			if got.State != tc.state || got.Question != tc.question || (got.ResumeAt != nil) != tc.resumes {
				t.Fatalf("%+v", got)
			}
		})
	}
}

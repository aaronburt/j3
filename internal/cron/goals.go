package cron

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

const (
	statusCancelled = "cancelled" // the user pressed Stop
	// statusInterrupted is a check-in cut off because core stopped.
	statusInterrupted = "interrupted"

	// checkinNotes is how far back a check-in's own log entries are looked for.
	checkinNotes = 50

	stuckQuestion    = "I have not been able to finish another step. Open the chat to see where I got to, and tell me how you want to go on."
	finishedQuestion = "Every step is ticked off. Is this goal finished, or is there more you want from it?"
)

// CheckinRunner runs one goal check-in turn. Like Runner, a call that needs
// approval blocks until the user answers it.
type CheckinRunner interface {
	BeginScheduled(sessionID string) (*agent.TurnHandle, error)
	RunScheduledTurn(ctx context.Context, handle *agent.TurnHandle, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error
}

// Checkin is what a finished check-in has to tell the user. Report is empty
// when there is nothing new.
type Checkin struct {
	Goal   store.Goal
	Report string
	Status string
	// AlreadyAsked is set when the heartbeat ran the check-in and it left the
	// goal's question as it was, so the user has been told of it before.
	AlreadyAsked bool
}

// Goals runs the check-ins of saved goals. Due times are stored, so a check-in
// missed while core was down runs once after it starts again. Between scheduled
// check-ins a heartbeat reads the stored goals and runs only those with open
// steps that can go on now; a beat that finds none calls no model.
type Goals struct {
	st     *store.Store
	runner CheckinRunner
	cfg    *config.Holder
	onDone func(agent.Event)

	// Deliver, when set, receives each check-in's result.
	Deliver func(Checkin)

	// Tidy, when set, rewrites the on-screen text of goals saved by older
	// versions. It runs before the first check-ins and again, if it failed, an
	// hour later.
	Tidy func(context.Context) error

	timeout  time.Duration
	interval time.Duration
	stopWait time.Duration
	now      func() time.Time

	mu      sync.Mutex
	base    context.Context
	cancel  context.CancelFunc
	running map[string]bool
	active  sync.WaitGroup
}

func NewGoals(st *store.Store, r CheckinRunner, cfg *config.Holder, onDone func(agent.Event)) *Goals {
	return &Goals{
		st:     st,
		runner: r,
		cfg:    cfg,
		onDone: onDone,
		// A check-in runs until it is finished or the user stops it; this only
		// ends one that nobody is watching, like a detached chat turn.
		timeout:  24 * time.Hour,
		interval: 30 * time.Second,
		stopWait: 5 * time.Second,
		now:      time.Now,
		running:  map[string]bool{},
	}
}

// Start checks for due goals now and then on a timer until Stop.
func (g *Goals) Start(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		return
	}
	g.base, g.cancel = context.WithCancel(ctx)
	base := g.base
	g.active.Add(1)
	go func() {
		defer g.active.Done()
		t := time.NewTicker(g.interval)
		defer t.Stop()
		tidy, tidyAt := g.Tidy, time.Time{}
		g.recoverInterrupted(base)
		var lastBeat time.Time
		for {
			if tidy != nil && !g.now().Before(tidyAt) {
				if err := tidy(base); err == nil {
					tidy = nil
				} else if base.Err() == nil {
					log.Printf("goals: tidy: %v", err)
					tidyAt = g.now().Add(time.Hour)
				}
			}
			g.RunDue()
			// Read each time, so a changed setting applies straight away.
			every := time.Duration(g.cfg.Load().Heartbeat()) * time.Minute
			if now := g.now(); every > 0 && now.Sub(lastBeat) >= every {
				g.Beat()
				lastBeat = now
			}
			select {
			case <-base.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (g *Goals) Stop() {
	g.mu.Lock()
	cancel := g.cancel
	g.base = nil
	g.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	done := make(chan struct{})
	go func() {
		g.active.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(g.stopWait):
	}
}

// recoverInterrupted lets the heartbeat resume check-ins that were cut off when
// core was killed.
func (g *Goals) recoverInterrupted(ctx context.Context) {
	// Held so that a check-in started meanwhile is not taken for a cut-off one.
	g.mu.Lock()
	defer g.mu.Unlock()
	goals, err := g.st.ListGoals(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("goals: list: %v", err)
		}
		return
	}
	for _, goal := range goals {
		if goal.LastCheckStatus == store.CheckRunning && !g.running[goal.ID] {
			g.settle(goal, statusInterrupted)
		}
	}
}

// RunDue starts a check-in for every active goal whose scheduled time has come.
func (g *Goals) RunDue() {
	g.startWhere(false, func(goal store.Goal, now time.Time) bool {
		return goal.Status == store.GoalActive && goal.NextCheckAt != nil && !goal.NextCheckAt.After(now)
	})
}

// Beat is the heartbeat: it carries on with every goal that can make progress
// before its next scheduled check-in.
func (g *Goals) Beat() {
	g.startWhere(true, func(goal store.Goal, now time.Time) bool {
		at := goal.ContinuesAt()
		return at != nil && !at.After(now)
	})
}

func (g *Goals) startWhere(beat bool, due func(store.Goal, time.Time) bool) {
	g.mu.Lock()
	base := g.base
	g.mu.Unlock()
	if base == nil {
		return
	}
	goals, err := g.st.ListGoals(base)
	if err != nil {
		if base.Err() == nil {
			log.Printf("goals: list: %v", err)
		}
		return
	}
	now := g.now()
	for _, goal := range goals {
		if !due(goal, now) {
			continue
		}
		// A busy chat keeps its due time and is retried next time.
		if err := g.start(goal.ID, beat); err != nil && !errors.Is(err, agent.ErrTurnAlreadyRunning) {
			log.Printf("goal %s: check-in: %v", goal.ID, err)
		}
	}
}

// CheckNow starts a check-in at the user's request, whatever the schedule says.
func (g *Goals) CheckNow(id string) error {
	return g.start(id, false)
}

// Wake starts work on a goal straight away if it has something to do now, such
// as one just created or whose question was just answered. If its chat is busy,
// the heartbeat picks it up later.
func (g *Goals) Wake(id string) {
	g.startWhere(true, func(goal store.Goal, now time.Time) bool {
		at := goal.ContinuesAt()
		return goal.ID == id && at != nil && !at.After(now)
	})
}

// start claims the goal's chat and runs the check-in in the background.
func (g *Goals) start(id string, beat bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	base := g.base
	if base == nil {
		return errSchedulerNotRunning
	}
	if g.running[id] {
		return agent.ErrTurnAlreadyRunning
	}
	goal, err := g.st.GetGoal(base, id)
	if err != nil {
		return err
	}
	if err := g.ensureSession(base, &goal); err != nil {
		g.record(id, errorStatus(err))
		return err
	}
	handle, err := g.runner.BeginScheduled(goal.SessionID)
	if err != nil {
		return err
	}
	before := goal
	now := g.now().UTC()
	goal, err = g.st.MutateGoal(base, id, func(x *store.Goal) (string, error) {
		x.LastCheckAt = &now
		x.LastCheckStatus = store.CheckRunning
		x.State, x.ResumeAt = "", nil
		if x.Status != store.GoalActive {
			return "", nil
		}
		next, err := agent.NextGoalCheck(x.Schedule, now)
		if err != nil {
			return "", err
		}
		x.NextCheckAt = next
		return "", nil
	})
	if err != nil {
		handle.Release()
		return err
	}
	g.running[id] = true
	g.active.Add(1)
	go func() {
		defer g.active.Done()
		status := g.run(base, goal, handle)
		if status == statusCancelled && base.Err() != nil {
			status = statusInterrupted
		}
		g.summarize(base, goal, status)
		g.settle(before, status)
		g.deliver(base, before, beat, status)
		g.mu.Lock()
		delete(g.running, id)
		g.mu.Unlock()
		if g.onDone != nil {
			g.onDone(agent.Event{Type: "goal_checkin", SessionID: goal.SessionID, Name: goal.Title, Text: status})
		}
	}()
	return nil
}

// ensureSession gives the goal a new chat if the user deleted its old one.
func (g *Goals) ensureSession(ctx context.Context, goal *store.Goal) error {
	if _, err := g.st.GetSession(ctx, goal.SessionID); err == nil {
		return nil
	}
	rc := g.cfg.Load()
	if rc.DefaultProvider == "" || rc.DefaultModel == "" {
		return errors.New("no model configured")
	}
	sessionID, err := agent.NewGoalSession(ctx, g.st, goal.Title, rc.DefaultProvider, rc.DefaultModel)
	if err != nil {
		return err
	}
	updated, err := g.st.MutateGoal(ctx, goal.ID, func(x *store.Goal) (string, error) {
		x.SessionID = sessionID
		return "", nil
	})
	if err != nil {
		return err
	}
	*goal = updated
	return nil
}

func (g *Goals) record(id, status string) {
	_, err := g.st.MutateGoal(context.Background(), id, func(x *store.Goal) (string, error) {
		x.LastCheckStatus = status
		return "", nil
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("goal %s: record check-in: %v", id, err)
	}
}

// settle records how a check-in ended and decides whether the heartbeat should
// carry on with the goal. before is the goal as it was when the check-in began.
//
// The state the check-in gave stands, except that a second "continue" in a row
// without finishing a step asks the user instead, so a goal that is stuck does
// not call the model on every beat. Without a state, the heartbeat goes on only
// after a check-in that got somewhere, was cut off, or failed for the first
// time in a row. Any other check-in without one keeps a wait that was already
// agreed, or else asks the user, so that no goal stops without a word.
func (g *Goals) settle(before store.Goal, status string) {
	_, err := g.st.MutateGoal(context.Background(), before.ID, func(x *store.Goal) (string, error) {
		x.LastCheckStatus = status
		if x.Status != store.GoalActive || status == statusCancelled {
			x.ResumeAt = nil
			return "", nil
		}
		progress := doneSteps(*x) > doneSteps(before) || len(before.Plan) == 0 && len(x.Plan) > 0
		if x.State == store.StateContinue && before.State == store.StateContinue && !progress {
			x.State, x.Question, x.ResumeAt = store.StateNeedsUser, stuckQuestion, nil
			return "", nil
		}
		if len(x.Plan) > 0 && !x.OpenSteps() && !isError(status) && status != statusInterrupted {
			// Nothing is left that the heartbeat would go on with.
			x.State, x.ResumeAt = store.StateNeedsUser, nil
			if x.Question == "" {
				x.Question = finishedQuestion
			}
			return "", nil
		}
		if x.State != "" || x.ResumeAt != nil {
			return "", nil
		}
		again := status == "ok" && progress
		switch {
		case status == statusInterrupted:
			again = true
		case isError(status):
			again = !isError(before.LastCheckStatus)
		}
		switch now := g.now().UTC(); {
		case again:
			x.ResumeAt = &now
		case before.State == store.StateWaiting && x.Question == "":
			x.State = store.StateWaiting
			if before.ResumeAt != nil && before.ResumeAt.After(now) {
				x.ResumeAt = before.ResumeAt
			}
		case !isError(status) && x.OpenSteps():
			x.State = store.StateNeedsUser
			if x.Question == "" {
				x.Question = stuckQuestion
			}
		}
		return "", nil
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("goal %s: record check-in: %v", before.ID, err)
	}
}

// summarize makes sure a check-in that ran to its end left a summary, using its
// report when the model did not write one. goal is as it was when it began.
func (g *Goals) summarize(ctx context.Context, goal store.Goal, status string) {
	if status == statusCancelled || status == statusInterrupted || isError(status) {
		return
	}
	notes, err := g.st.GoalNotes(ctx, goal.ID, checkinNotes)
	if err != nil {
		log.Printf("goal %s: read progress: %v", goal.ID, err)
		return
	}
	own := slices.DeleteFunc(notes, func(n store.GoalNote) bool { return n.CheckinAt == nil || !n.CheckinAt.Equal(*goal.LastCheckAt) })
	report := finalReply(ctx, g.st, goal.SessionID, status)
	if slices.ContainsFunc(own, func(n store.GoalNote) bool { return n.Summary != "" }) || report == "" && len(own) > 0 {
		return
	}
	_, err = g.st.RecordGoal(ctx, goal.ID, func(x *store.Goal) (store.GoalNote, error) {
		entry := agent.FallbackSummary(*x, report)
		entry.CheckinAt = goal.LastCheckAt
		return entry, nil
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("goal %s: record summary: %v", goal.ID, err)
	}
}

func isError(status string) bool { return strings.HasPrefix(status, "error: ") }

func doneSteps(g store.Goal) int {
	n := 0
	for _, st := range g.Plan {
		if st.Done {
			n++
		}
	}
	return n
}

// deliver passes on the result. A run cut short by shutdown, or one whose goal
// was deleted meanwhile, has nothing to tell anyone.
func (g *Goals) deliver(ctx context.Context, before store.Goal, beat bool, status string) {
	if g.Deliver == nil || ctx.Err() != nil || status == statusCancelled {
		return
	}
	goal, err := g.st.GetGoal(ctx, before.ID)
	if err != nil {
		return
	}
	g.Deliver(Checkin{Goal: goal, Report: finalReply(ctx, g.st, goal.SessionID, status), Status: status, AlreadyAsked: beat && goal.Question == before.Question})
}

func (g *Goals) run(base context.Context, goal store.Goal, handle *agent.TurnHandle) string {
	ctx, cancel := context.WithCancelCause(base)
	defer cancel(nil)
	clock := newRunClock(g.timeout, func() { cancel(context.DeadlineExceeded) })
	defer clock.stop()
	var (
		mu       sync.Mutex
		denied   int
		runError string
	)
	err := g.runner.RunScheduledTurn(ctx, handle, goal.SessionID, agent.GoalCheckinPrompt(goal), 0, func(e agent.Event) {
		switch e.Type {
		case "approval_required":
			// Time spent waiting for the user does not count.
			clock.pause()
		case "approval_resolved":
			clock.resume()
		}
		mu.Lock()
		defer mu.Unlock()
		if isDenied(e) {
			denied++
		}
		if e.Type == "error" && e.Text != "" && runError == "" {
			runError = e.Text
		}
	})
	mu.Lock()
	defer mu.Unlock()
	switch {
	case err != nil && errors.Is(context.Cause(ctx), context.DeadlineExceeded):
		return errorStatus(context.DeadlineExceeded)
	case errors.Is(err, context.Canceled):
		return statusCancelled
	case err != nil:
		return errorStatus(err)
	case runError != "":
		return errorStatus(errors.New(runError))
	case denied > 0:
		return fmt.Sprintf("%d tool denied", denied)
	}
	return "ok"
}

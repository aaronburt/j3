package cron

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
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
}

// Goals runs the scheduled check-ins of saved goals. Due times are stored, so
// a check-in missed while core was down runs once after it starts again.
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

// RunDue starts a check-in for every active goal whose time has come.
func (g *Goals) RunDue() {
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
		if goal.Status != store.GoalActive || goal.NextCheckAt == nil || goal.NextCheckAt.After(now) {
			continue
		}
		// A busy chat keeps its due time and is retried on the next tick.
		if err := g.start(goal.ID); err != nil && !errors.Is(err, agent.ErrTurnAlreadyRunning) {
			log.Printf("goal %s: check-in: %v", goal.ID, err)
		}
	}
}

// CheckNow starts a check-in at the user's request, whatever the schedule says.
func (g *Goals) CheckNow(id string) error {
	return g.start(id)
}

// start claims the goal's chat and runs the check-in in the background.
func (g *Goals) start(id string) error {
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
	now := g.now().UTC()
	goal, err = g.st.MutateGoal(base, id, func(x *store.Goal) (string, error) {
		x.LastCheckAt = &now
		x.LastCheckStatus = "running"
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
		g.record(id, status)
		g.deliver(base, id, status)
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

// deliver passes on the result. A run cut short by shutdown, or one whose goal
// was deleted meanwhile, has nothing to tell anyone.
func (g *Goals) deliver(ctx context.Context, id, status string) {
	if g.Deliver == nil || ctx.Err() != nil || status == "cancelled" {
		return
	}
	goal, err := g.st.GetGoal(ctx, id)
	if err != nil {
		return
	}
	g.Deliver(Checkin{Goal: goal, Report: finalReply(ctx, g.st, goal.SessionID, status), Status: status})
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
		return "cancelled"
	case err != nil:
		return errorStatus(err)
	case runError != "":
		return errorStatus(errors.New(runError))
	case denied > 0:
		return fmt.Sprintf("%d tool denied", denied)
	}
	return "ok"
}

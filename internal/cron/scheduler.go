package cron

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	robfig "github.com/robfig/cron/v3"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

func ValidSchedule(schedule string) error {
	_, err := agent.ParseSchedule(schedule)
	return err
}

var errSchedulerNotRunning = errors.New("cron scheduler is not running")

// Runner runs one job. A call that needs approval blocks until the user
// answers, emitting approval_required and then approval_resolved.
type Runner interface {
	RunScheduled(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error
}

// Result is what a finished run has to tell the user. Report is empty when
// there is nothing new.
type Result struct {
	Job       store.CronJob
	SessionID string
	Report    string
	Status    string
}

type Scheduler struct {
	// Deliver, when set, receives each run's result.
	Deliver func(context.Context, Result)
	// Script, when set, is tried before a run. It reports whether it did the
	// job's work itself, so that no model is called.
	Script   func(context.Context, store.CronJob) bool
	st       *store.Store
	runner   Runner
	cfg      *config.Holder
	onDone   func(agent.Event)
	timeout  time.Duration
	stopWait time.Duration

	reloadMu sync.Mutex
	mu       sync.Mutex
	base     context.Context
	cancel   context.CancelFunc
	cron     *robfig.Cron
	started  bool
	stopped  bool
	active   sync.WaitGroup
	stopDone chan struct{}

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

func New(st *store.Store, r Runner, cfg *config.Holder, onDone func(agent.Event)) *Scheduler {
	return &Scheduler{
		st:       st,
		runner:   r,
		cfg:      cfg,
		onDone:   onDone,
		timeout:  10 * time.Minute,
		stopWait: 5 * time.Second,
		locks:    map[string]*sync.Mutex{},
	}
}

// Validate reports whether schedule is a five-field cron expression.
func (s *Scheduler) Validate(schedule string) error { return ValidSchedule(schedule) }

func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started || s.stopped {
		s.mu.Unlock()
		return nil
	}
	base, cancel := context.WithCancel(ctx)
	s.base = base
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()
	if err := s.Reload(ctx); err != nil {
		s.Stop()
		return err
	}
	return nil
}

func (s *Scheduler) Reload(ctx context.Context) error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return nil
	}
	jobs, err := s.st.ListCrons(ctx)
	if err != nil {
		return err
	}
	c := robfig.New()
	var overdue []store.CronJob
	now := time.Now()
	for _, job := range jobs {
		if !job.Enabled {
			continue
		}
		j := job
		parsed, err := agent.ParseSchedule(j.Schedule)
		if err != nil {
			if rerr := s.st.RecordCronRun(context.WithoutCancel(ctx), j.ID, "invalid schedule", ""); rerr != nil {
				log.Printf("cron %s: record invalid schedule: %v", j.ID, rerr)
			}
			continue
		}
		if j.RunOnce {
			if j.DueAt == 0 {
				next := parsed.Next(now)
				if !next.IsZero() {
					if err := s.st.SetCronDue(ctx, j.ID, next.Unix()); err != nil {
						return err
					}
				}
			} else if j.DueAt <= now.Unix() {
				// Core was down when it was due, or stopped during its run.
				overdue = append(overdue, j)
			}
		}
		c.Schedule(parsed, robfig.FuncJob(func() { s.tick(j) }))
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	old := s.cron
	if old != nil {
		old.Stop()
	}
	s.cron = c
	started := s.started
	if started {
		c.Start()
	}
	s.mu.Unlock()
	if started {
		// A job that is running already is skipped by its lock.
		for _, j := range overdue {
			go s.tick(j)
		}
	}
	return nil
}

func (s *Scheduler) Stop() {
	s.mu.Lock()
	if s.stopped {
		done := s.stopDone
		s.mu.Unlock()
		if done != nil {
			<-done
		}
		return
	}
	s.stopped = true
	s.started = false
	c := s.cron
	s.cron = nil
	cancel := s.cancel
	s.cancel = nil
	s.base = nil
	done := make(chan struct{})
	s.stopDone = done
	if c != nil {
		c.Stop()
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	wait := s.stopWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	finished := make(chan struct{})
	go func() {
		s.active.Wait()
		close(finished)
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-finished:
	case <-timer.C:
	}
	close(done)
}

func (s *Scheduler) RunNow(id string) error {
	s.mu.Lock()
	if !s.started || s.stopped || s.base == nil {
		s.mu.Unlock()
		return errSchedulerNotRunning
	}
	base := s.base
	s.active.Add(1)
	s.mu.Unlock()
	jobs, err := s.st.ListCrons(context.Background())
	if err != nil {
		s.active.Done()
		return err
	}
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		s.active.Done()
		return errSchedulerNotRunning
	}
	for _, job := range jobs {
		if job.ID != id {
			continue
		}
		go func(job store.CronJob) {
			defer s.active.Done()
			s.runTracked(base, job)
		}(job)
		return nil
	}
	s.active.Done()
	return store.ErrNotFound
}

func (s *Scheduler) tick(job store.CronJob) {
	s.mu.Lock()
	base := s.base
	started := s.started
	s.mu.Unlock()
	if !started || base == nil {
		return
	}
	s.runJob(base, job)
}

func (s *Scheduler) beginRun() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.active.Add(1)
	return true
}

func (s *Scheduler) jobLock(id string) *sync.Mutex {
	s.locksMu.Lock()
	defer s.locksMu.Unlock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	m, ok := s.locks[id]
	if !ok {
		m = &sync.Mutex{}
		s.locks[id] = m
	}
	return m
}

func (s *Scheduler) runJob(ctx context.Context, job store.CronJob) {
	if !s.beginRun() {
		return
	}
	defer s.active.Done()
	if job.RunOnce {
		s.runOneOff(ctx, job)
		return
	}
	s.runTracked(ctx, job)
}

// maxAttempts is how often a one-off job's run is started. A second start
// covers a restart; more could repeat its actions, or a crash it causes, for ever.
const maxAttempts = 2

const retryNote = "\n\n(An earlier attempt at this job was cut off by a restart. Check what it already did before repeating anything that changes something.)"

// runOneOff runs a one-off job's scheduled run. The job stays enabled until the
// run is over, so one cut off by a restart is run again.
func (s *Scheduler) runOneOff(ctx context.Context, job store.CronJob) {
	mu := s.jobLock(job.ID)
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	jobs, err := s.st.ListCrons(ctx)
	if err != nil {
		log.Printf("cron %s: read one-off: %v", job.ID, err)
		return
	}
	i := slices.IndexFunc(jobs, func(j store.CronJob) bool { return j.ID == job.ID })
	// An earlier run may have finished the job since this one was queued.
	if i < 0 || !jobs[i].Enabled {
		return
	}
	job = jobs[i]
	done := context.WithoutCancel(ctx)
	finish := func() {
		if err := s.st.FinishOneOff(done, job.ID, job.DueAt); err != nil {
			log.Printf("cron %s: disable one-off: %v", job.ID, err)
		}
		if err := s.Reload(done); err != nil {
			log.Printf("cron %s: reload: %v", job.ID, err)
		}
	}
	if job.Attempts >= maxAttempts {
		status := errorStatus(errors.New("cut off by a restart twice, so not run again"))
		if err := s.st.RecordCronRun(done, job.ID, status, ""); err != nil {
			log.Printf("cron %s: record run: %v", job.ID, err)
		}
		finish()
		if s.Deliver != nil {
			s.Deliver(ctx, Result{Job: job, Status: status})
		}
		return
	}
	// A job that cannot be counted is not run: it could then repeat for ever.
	if err := s.st.StartCronAttempt(done, job.ID); err != nil {
		log.Printf("cron %s: count attempt: %v", job.ID, err)
		return
	}
	if job.Attempts > 0 {
		job.Prompt += retryNote
	}
	s.runLocked(ctx, job, finish)
}

func (s *Scheduler) runTracked(ctx context.Context, job store.CronJob) {
	mu := s.jobLock(job.ID)
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	s.runLocked(ctx, job, nil)
}

// runLocked runs the job under its lock. finish, if set, is called once the run
// is over, unless core is shutting down.
func (s *Scheduler) runLocked(ctx context.Context, job store.CronJob, finish func()) {
	// The job passed in is from the last Reload; pick up its latest report.
	if jobs, err := s.st.ListCrons(ctx); err == nil {
		for _, j := range jobs {
			if j.ID == job.ID {
				job.LastReport = j.LastReport
			}
		}
	}
	// A scripted run has no chat and nothing to report.
	status, sessionID := "ok", ""
	if s.Script == nil || !s.Script(ctx, job) {
		status, sessionID = s.execute(ctx, job)
	}
	if err := s.st.RecordCronRun(context.WithoutCancel(ctx), job.ID, status, sessionID); err != nil {
		log.Printf("cron %s: record run: %v", job.ID, err)
	}
	if s.onDone != nil {
		s.onDone(agent.Event{Type: "cron_completed", SessionID: sessionID, Name: job.Name, Text: status})
	}
	// A run cut short by shutdown has nothing to tell anyone.
	if ctx.Err() != nil {
		return
	}
	if finish != nil {
		finish()
	}
	report := s.report(ctx, sessionID, status)
	if report != "" {
		if err := s.st.SetCronReport(ctx, job.ID, report); err != nil {
			log.Printf("cron %s: save report: %v", job.ID, err)
		}
	}
	if s.Deliver != nil {
		s.Deliver(ctx, Result{Job: job, SessionID: sessionID, Report: report, Status: status})
	}
}

// report is the run's final reply, or "" if it failed or had nothing to say.
func (s *Scheduler) report(ctx context.Context, sessionID, status string) string {
	return finalReply(ctx, s.st, sessionID, status)
}

func finalReply(ctx context.Context, st *store.Store, sessionID, status string) string {
	if sessionID == "" || strings.HasPrefix(status, "error: ") {
		return ""
	}
	msgs, err := st.Messages(ctx, sessionID, 0)
	if err != nil {
		log.Printf("cron: read report: %v", err)
		return ""
	}
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != "assistant" {
		return ""
	}
	text := strings.TrimSpace(msgs[len(msgs)-1].Text)
	if agent.IsNothingToReport(text) {
		return ""
	}
	return text
}

func (s *Scheduler) execute(ctx context.Context, job store.CronJob) (string, string) {
	rc := s.cfg.Load()
	provider := job.Provider
	if provider == "" {
		provider = rc.DefaultProvider
	}
	model := job.Model
	if model == "" {
		model = rc.DefaultModel
	}
	if provider == "" || model == "" {
		return "no model configured", ""
	}
	sessionID := newID()
	sess := store.Session{ID: sessionID, Title: "[cron] " + job.Name, Provider: provider, Model: model}
	if err := s.st.CreateSession(ctx, sess); err != nil {
		return errorStatus(err), ""
	}
	timeout := s.timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	runCtx, cancel := context.WithCancelCause(agent.WithPreviousReport(ctx, job.LastReport))
	defer cancel(nil)
	clock := newRunClock(timeout, func() { cancel(context.DeadlineExceeded) })
	defer clock.stop()
	var (
		denied   atomic.Int64
		errMu    sync.Mutex
		runError string
	)
	err := s.runner.RunScheduled(runCtx, sessionID, job.Prompt, job.MaxSteps, func(e agent.Event) {
		switch e.Type {
		case "approval_required":
			// Time spent waiting for the user does not count.
			clock.pause()
		case "approval_resolved":
			clock.resume()
		}
		if isDenied(e) {
			denied.Add(1)
		}
		if e.Type == "error" && e.Text != "" {
			errMu.Lock()
			if runError == "" {
				runError = e.Text
			}
			errMu.Unlock()
		}
	})
	if err != nil && errors.Is(context.Cause(runCtx), context.DeadlineExceeded) {
		err = context.DeadlineExceeded
	}
	if err != nil {
		return errorStatus(err), sessionID
	}
	errMu.Lock()
	eventErr := runError
	errMu.Unlock()
	if eventErr != "" {
		return errorStatus(errors.New(eventErr)), sessionID
	}
	if n := denied.Load(); n > 0 {
		return fmt.Sprintf("%d tool denied", n), sessionID
	}
	return "ok", sessionID
}

// runClock limits how long a run may spend working.
type runClock struct {
	mu      sync.Mutex
	timer   *time.Timer
	left    time.Duration
	started time.Time
	paused  bool
}

func newRunClock(limit time.Duration, expire func()) *runClock {
	return &runClock{timer: time.AfterFunc(limit, expire), left: limit, started: time.Now()}
}

func (c *runClock) pause() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.paused && c.timer.Stop() {
		c.paused = true
		c.left -= time.Since(c.started)
	}
}

func (c *runClock) resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.paused {
		c.paused = false
		c.started = time.Now()
		c.timer.Reset(c.left)
	}
}

func (c *runClock) stop() { c.timer.Stop() }

func isDenied(e agent.Event) bool {
	if e.Type != "tool_output" {
		return false
	}
	if strings.HasPrefix(e.Text, "Denied by classifier: ") {
		return true
	}
	switch e.Text {
	case "Denied by policy", "Denied by user", "Denied: approval is not available in headless runs", "Denied: approval is not available", "Denied: the approval request expired":
		return true
	}
	return false
}

func errorStatus(err error) string {
	msg := []rune(err.Error())
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return "error: " + string(msg)
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

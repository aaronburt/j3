package cron

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	robfig "github.com/robfig/cron/v3"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

var scheduleParser = robfig.NewParser(robfig.Minute | robfig.Hour | robfig.Dom | robfig.Month | robfig.Dow)

func ValidSchedule(schedule string) error {
	_, err := scheduleParser.Parse(schedule)
	return err
}

var errSchedulerNotRunning = errors.New("cron scheduler is not running")

type Runner interface {
	RunHeadless(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error
}

type Scheduler struct {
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
	c := robfig.New(robfig.WithParser(scheduleParser))
	for _, job := range jobs {
		if !job.Enabled {
			continue
		}
		j := job
		if _, err := c.AddFunc(j.Schedule, func() { s.tick(j) }); err != nil {
			if rerr := s.st.RecordCronRun(context.WithoutCancel(ctx), j.ID, "invalid schedule", ""); rerr != nil {
				log.Printf("cron %s: record invalid schedule: %v", j.ID, rerr)
			}
			continue
		}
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
	if s.started {
		c.Start()
	}
	s.mu.Unlock()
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
	s.runTracked(ctx, job)
}

func (s *Scheduler) runTracked(ctx context.Context, job store.CronJob) {
	mu := s.jobLock(job.ID)
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	status, sessionID := s.execute(ctx, job)
	if err := s.st.RecordCronRun(context.WithoutCancel(ctx), job.ID, status, sessionID); err != nil {
		log.Printf("cron %s: record run: %v", job.ID, err)
	}
	if s.onDone != nil {
		s.onDone(agent.Event{Type: "cron_completed", SessionID: sessionID, Name: job.Name, Text: status})
	}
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
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var (
		denied   atomic.Int64
		errMu    sync.Mutex
		runError string
	)
	err := s.runner.RunHeadless(runCtx, sessionID, job.Prompt, job.MaxSteps, func(e agent.Event) {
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

func isDenied(e agent.Event) bool {
	if e.Type != "tool_output" {
		return false
	}
	if strings.HasPrefix(e.Text, "Denied by classifier: ") {
		return true
	}
	switch e.Text {
	case "Denied by policy", "Denied by user", "Denied: approval is not available in headless runs", "Denied: approval is not available":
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

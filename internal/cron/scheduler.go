package cron

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

type Runner interface {
	RunHeadless(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error
}

type Scheduler struct {
	st      *store.Store
	runner  Runner
	cfg     *config.Holder
	onDone  func(agent.Event)
	timeout time.Duration

	mu      sync.Mutex
	base    context.Context
	cancel  context.CancelFunc
	cron    *robfig.Cron
	started bool

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

func New(st *store.Store, r Runner, cfg *config.Holder, onDone func(agent.Event)) *Scheduler {
	return &Scheduler{
		st:      st,
		runner:  r,
		cfg:     cfg,
		onDone:  onDone,
		timeout: 10 * time.Minute,
		locks:   map[string]*sync.Mutex{},
	}
}

func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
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
	old := s.cron
	s.cron = c
	started := s.started
	s.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	if started && c != nil {
		c.Start()
	}
	return nil
}

func (s *Scheduler) Stop() {
	s.mu.Lock()
	c := s.cron
	cancel := s.cancel
	s.cron = nil
	s.cancel = nil
	s.base = nil
	s.started = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c == nil {
		return
	}
	done := c.Stop()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-done.Done():
	case <-timer.C:
	}
}

func (s *Scheduler) RunNow(id string) error {
	jobs, err := s.st.ListCrons(context.Background())
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if job.ID != id {
			continue
		}
		s.mu.Lock()
		base := s.base
		s.mu.Unlock()
		if base == nil {
			base = context.Background()
		}
		go s.runJob(base, job)
		return nil
	}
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

func (s *Scheduler) jobLock(id string) *sync.Mutex {
	s.locksMu.Lock()
	defer s.locksMu.Unlock()
	m, ok := s.locks[id]
	if !ok {
		m = &sync.Mutex{}
		s.locks[id] = m
	}
	return m
}

func (s *Scheduler) runJob(ctx context.Context, job store.CronJob) {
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
	var denied atomic.Int64
	err := s.runner.RunHeadless(runCtx, sessionID, job.Prompt, job.MaxSteps, func(e agent.Event) {
		if e.Type == "tool_output" && strings.HasPrefix(e.Text, "Denied") {
			denied.Add(1)
		}
	})
	if err != nil {
		return errorStatus(err), sessionID
	}
	if n := denied.Load(); n > 0 {
		return fmt.Sprintf("%d tool denied", n), sessionID
	}
	return "ok", sessionID
}

func errorStatus(err error) string {
	msg := err.Error()
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return "error: " + msg
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

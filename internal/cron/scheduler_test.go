package cron

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

type fakeRunner struct {
	fn func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error
}

func (f *fakeRunner) RunScheduled(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
	return f.fn(ctx, sessionID, prompt, maxSteps, emit)
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func holder(provider, model string) *config.Holder {
	return config.NewHolder(&config.RuntimeConfig{DefaultProvider: provider, DefaultModel: model})
}

func job(id string) store.CronJob {
	return store.CronJob{ID: id, Name: "daily", Schedule: "0 9 * * *", Prompt: "say hi", MaxSteps: 7, Enabled: true}
}

func getCron(t *testing.T, st *store.Store, id string) store.CronJob {
	t.Helper()
	jobs, err := st.ListCrons(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("cron %s not found", id)
	return store.CronJob{}
}

func TestValidSchedule(t *testing.T) {
	if err := ValidSchedule("0 9 * * *"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "* * * *", "not a schedule", "@every 1m"} {
		if err := ValidSchedule(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestRunNow(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{}, 1)
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		if prompt != "say hi" || maxSteps != 7 {
			t.Errorf("runner got prompt=%q steps=%d", prompt, maxSteps)
		}
		ran <- struct{}{}
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	if err := s.RunNow("j1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("RunNow did not run job")
	}
	deadline := time.Now().Add(2 * time.Second)
	for getCron(t, st, "j1").LastStatus != "ok" {
		if time.Now().After(deadline) {
			t.Fatal("RunNow did not record status")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.RunNow("missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing RunNow error = %v", err)
	}
}

func TestRunNowRequiresRunningScheduler(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	var runs atomic.Int32
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		runs.Add(1)
		return nil
	}}
	notStarted := New(st, r, holder("p", "m"), nil)
	if err := notStarted.RunNow("j1"); err == nil {
		t.Fatal("RunNow before Start should fail")
	}
	s := New(st, r, holder("p", "m"), nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	if err := s.RunNow("j1"); err == nil {
		t.Fatal("RunNow after Stop should fail")
	}
	time.Sleep(50 * time.Millisecond)
	if runs.Load() != 0 {
		t.Fatalf("job ran while scheduler stopped: %d", runs.Load())
	}
}

func TestStopWaitsForRunNow(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	var finished atomic.Bool
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		close(entered)
		<-ctx.Done()
		time.Sleep(80 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	}}
	s := New(st, r, holder("p", "m"), nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.RunNow("j1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("RunNow job did not start")
	}
	s.Stop()
	if !finished.Load() {
		t.Fatal("Stop returned before the RunNow job finished")
	}
}

func TestRunNowConcurrentWithStop(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	jobs := make([]store.CronJob, 4)
	for i := range jobs {
		jobs[i] = job(fmt.Sprintf("j%d", i))
		if err := st.SaveCron(ctx, jobs[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
			return nil
		}}
		s := New(st, r, holder("p", "m"), nil)
		if err := s.Start(ctx); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				s.RunNow(id)
			}(j.ID)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Stop()
		}()
		wg.Wait()
	}
}

func TestRunJobOK(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	var (
		gotSession string
		gotPrompt  string
		gotSteps   int
		done       []agent.Event
	)
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		gotSession = sessionID
		gotPrompt = prompt
		gotSteps = maxSteps
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "ok output"})
		return nil
	}}
	s := New(st, r, holder("p", "m"), func(e agent.Event) { done = append(done, e) })
	s.runJob(ctx, job("j1"))

	if gotPrompt != "say hi" || gotSteps != 7 || gotSession == "" {
		t.Fatalf("runner got session=%q prompt=%q steps=%d", gotSession, gotPrompt, gotSteps)
	}
	sess, err := st.GetSession(ctx, gotSession)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "[cron] daily" || sess.Provider != "p" || sess.Model != "m" {
		t.Fatalf("session %+v", sess)
	}
	j := getCron(t, st, "j1")
	if j.LastStatus != "ok" || j.LastSessionID != gotSession || j.LastRunAt == nil {
		t.Fatalf("cron after run %+v", j)
	}
	if len(done) != 1 || done[0].Type != "cron_completed" || done[0].SessionID != gotSession || done[0].Name != "daily" || done[0].Text != "ok" {
		t.Fatalf("onDone %+v", done)
	}
}

func TestRunJobJobProviderOverridesDefaults(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	j := job("j1")
	j.Provider = "jp"
	j.Model = "jm"
	if err := st.SaveCron(ctx, j); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.runJob(ctx, j)
	got := getCron(t, st, "j1")
	sess, err := st.GetSession(ctx, got.LastSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Provider != "jp" || sess.Model != "jm" {
		t.Fatalf("session %+v", sess)
	}
}

func TestRunJobDeniedTools(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Denied by policy"})
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Denied: approval is not available in headless runs"})
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Denied by user"})
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Denied by classifier: unsafe"})
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Denied by sandbox startup"})
		emit(agent.Event{Type: "tool_output", SessionID: sessionID, Text: "Allowed output"})
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.runJob(ctx, job("j1"))
	if got := getCron(t, st, "j1").LastStatus; got != "4 tool denied" {
		t.Fatalf("status %q", got)
	}
}

func TestRunJobErrorEventRecorded(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		emit(agent.Event{Type: "error", SessionID: sessionID, Text: "stopped after 7 steps"})
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.runJob(ctx, job("j1"))
	if got := getCron(t, st, "j1").LastStatus; got != "error: stopped after 7 steps" {
		t.Fatalf("status %q", got)
	}
}

func TestRunJobErrorTruncated(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		return errors.New(strings.Repeat("x", 120))
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.runJob(ctx, job("j1"))
	got := getCron(t, st, "j1").LastStatus
	if got != "error: "+strings.Repeat("x", 80) {
		t.Fatalf("status %q", got)
	}
}

func TestRunJobErrorTruncatedRunes(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		return errors.New(strings.Repeat("é", 100))
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.runJob(ctx, job("j1"))
	got := getCron(t, st, "j1").LastStatus
	if got != "error: "+strings.Repeat("é", 80) {
		t.Fatalf("status %q", got)
	}
}

func TestRunJobTimeout(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.timeout = 50 * time.Millisecond
	s.runJob(ctx, job("j1"))
	got := getCron(t, st, "j1").LastStatus
	if got != "error: context deadline exceeded" {
		t.Fatalf("status %q", got)
	}
}

func TestRunJobNoModelConfigured(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	called := false
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		called = true
		return nil
	}}
	var done []agent.Event
	s := New(st, r, holder("", ""), func(e agent.Event) { done = append(done, e) })
	s.runJob(ctx, job("j1"))
	if called {
		t.Fatal("runner called without model")
	}
	got := getCron(t, st, "j1")
	if got.LastStatus != "no model configured" || got.LastSessionID != "" {
		t.Fatalf("cron %+v", got)
	}
	if len(done) != 1 || done[0].Text != "no model configured" || done[0].SessionID != "" {
		t.Fatalf("onDone %+v", done)
	}
}

func TestRunJobSkipsOverlap(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		if runs.Add(1) == 1 {
			close(entered)
		}
		<-release
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.runJob(ctx, job("j1"))
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first run did not start")
	}
	s.runJob(ctx, job("j1"))
	if runs.Load() != 1 {
		t.Fatalf("overlapping run started: %d", runs.Load())
	}
	close(release)
	wg.Wait()
	if got := getCron(t, st, "j1").LastStatus; got != "ok" {
		t.Fatalf("status %q", got)
	}
}

func TestReloadSkipsDisabledAndInvalid(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	valid := store.CronJob{ID: "ok", Name: "ok", Schedule: "0 9 * * *", Prompt: "hi", Enabled: true}
	disabled := store.CronJob{ID: "off", Name: "off", Schedule: "0 9 * * *", Prompt: "hi", Enabled: false}
	invalid := store.CronJob{ID: "bad", Name: "bad", Schedule: "not a schedule", Prompt: "hi", Enabled: true}
	for _, j := range []store.CronJob{valid, disabled, invalid} {
		if err := st.SaveCron(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	s := New(st, &fakeRunner{}, holder("p", "m"), nil)
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(s.cron.Entries()); got != 1 {
		t.Fatalf("entries %d", got)
	}
	if got := getCron(t, st, "bad").LastStatus; got != "invalid schedule" {
		t.Fatalf("invalid status %q", got)
	}
	if got := getCron(t, st, "off").LastStatus; got != "" {
		t.Fatalf("disabled status %q", got)
	}
	if got := getCron(t, st, "ok").LastStatus; got != "" {
		t.Fatalf("valid status %q", got)
	}
}

func TestStartStopAndReload(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	called := make(chan struct{}, 1)
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		select {
		case called <- struct{}{}:
		default:
		}
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		s.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return")
	}
	if s.cron != nil || s.started {
		t.Fatal("scheduler still active after Stop")
	}
}

func TestStopCancelsRunningJob(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}
	s := New(st, r, holder("p", "m"), nil)
	var wg sync.WaitGroup
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	s.base = base
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.runJob(base, job("j1"))
	}()
	<-entered
	s.Stop()
	wg.Wait()
}

func TestRunJobTimeoutSurvivesReload(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.timeout = 50 * time.Millisecond
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.tick(job("j1"))
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not time out")
	}
	if got := getCron(t, st, "j1").LastStatus; got != "error: context deadline exceeded" {
		t.Fatalf("status %q", got)
	}
}

func TestStopWaitsForRunningJob(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	var finished atomic.Bool
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		close(entered)
		<-ctx.Done()
		time.Sleep(80 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	}}
	s := New(st, r, holder("p", "m"), nil)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.tick(job("j1"))
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start")
	}
	s.Stop()
	if !finished.Load() {
		t.Fatal("Stop returned before the running job finished")
	}
	wg.Wait()
}

func TestStopTimesOutWaiting(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		close(entered)
		<-release
		return nil
	}}
	s := New(st, r, holder("p", "m"), nil)
	s.stopWait = 100 * time.Millisecond
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.tick(job("j1"))
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start")
	}
	start := time.Now()
	s.Stop()
	elapsed := time.Since(start)
	if elapsed < 80*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("Stop waited %v", elapsed)
	}
	close(release)
	wg.Wait()
}

func TestStopIdempotentAndPreventsRestart(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	s := New(st, &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		return nil
	}}, holder("p", "m"), nil)
	s.Stop()
	s.Stop()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	active := s.cron != nil || s.started || !s.stopped
	s.mu.Unlock()
	if active {
		t.Fatal("scheduler restarted after Stop")
	}
	s.Stop()
}

func TestStopConcurrentWithTicks(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	jobs := make([]store.CronJob, 8)
	for i := range jobs {
		jobs[i] = job(fmt.Sprintf("j%d", i))
		if err := st.SaveCron(ctx, jobs[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		r := &fakeRunner{fn: func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
			return nil
		}}
		s := New(st, r, holder("p", "m"), nil)
		if err := s.Start(ctx); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			go func(j store.CronJob) {
				defer wg.Done()
				s.tick(j)
			}(j)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Stop()
		}()
		wg.Wait()
	}
}

func TestConcurrentReloadAndStopNoLeak(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if err := st.SaveCron(ctx, job("j1")); err != nil {
		t.Fatal(err)
	}
	noop := func(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(agent.Event)) error {
		return nil
	}
	warm := New(st, &fakeRunner{fn: noop}, holder("p", "m"), nil)
	if err := warm.Start(ctx); err != nil {
		t.Fatal(err)
	}
	warm.Stop()
	time.Sleep(50 * time.Millisecond)
	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		s := New(st, &fakeRunner{fn: noop}, holder("p", "m"), nil)
		if err := s.Start(ctx); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for k := 0; k < 4; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.Reload(ctx)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Stop()
		}()
		wg.Wait()
		s.mu.Lock()
		active := s.cron != nil || s.started || !s.stopped
		s.mu.Unlock()
		if active {
			t.Fatal("scheduler state persists after Stop")
		}
	}
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+8 {
		t.Fatalf("leaked goroutines: before %d after %d", before, after)
	}
}

func TestRunClockPauses(t *testing.T) {
	var expired atomic.Bool
	c := newRunClock(80*time.Millisecond, func() { expired.Store(true) })
	defer c.stop()
	c.pause()
	time.Sleep(160 * time.Millisecond)
	if expired.Load() {
		t.Fatal("expired while waiting for the user")
	}
	c.resume()
	time.Sleep(200 * time.Millisecond)
	if !expired.Load() {
		t.Fatal("did not expire after resuming")
	}
}

func TestRunJobDeliversReport(t *testing.T) {
	ctx := context.Background()
	for reply, want := range map[string]string{"fare dropped": "fare dropped", "NOTHING_TO_REPORT.": ""} {
		st := openStore(t)
		if err := st.SaveCron(ctx, job("j1")); err != nil {
			t.Fatal(err)
		}
		r := &fakeRunner{fn: func(ctx context.Context, sessionID, _ string, _ int, _ func(agent.Event)) error {
			_, err := st.AddMessage(ctx, store.Message{SessionID: sessionID, Role: "assistant", Text: reply, PayloadJSON: "{}"})
			return err
		}}
		s := New(st, r, holder("p", "m"), nil)
		var got []Result
		s.Deliver = func(_ context.Context, res Result) { got = append(got, res) }
		s.runJob(ctx, job("j1"))
		if len(got) != 1 || got[0].Report != want || got[0].Status != "ok" {
			t.Fatalf("%q: delivered %+v", reply, got)
		}
		if saved := getCron(t, st, "j1").LastReport; saved != want {
			t.Fatalf("%q: saved report %q", reply, saved)
		}
	}
}

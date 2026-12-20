package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
)

type steerTestLLM struct {
	mu      sync.Mutex
	calls   [][]schemas.ChatMessage
	started chan struct{}
	once    sync.Once
}

func (l *steerTestLLM) StreamTurn(ctx context.Context, _, _ string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	l.mu.Lock()
	call := len(l.calls)
	l.calls = append(l.calls, msgs)
	l.mu.Unlock()
	if call == 0 {
		onDelta("partial ")
		l.once.Do(func() { close(l.started) })
		<-ctx.Done()
		return llm.Turn{}, ctx.Err()
	}
	onDelta("steered answer")
	return llm.Turn{Text: "steered answer", TokensIn: 10, TokensOut: 2}, nil
}

func (l *steerTestLLM) snapshot() [][]schemas.ChatMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([][]schemas.ChatMessage, len(l.calls))
	copy(out, l.calls)
	return out
}

func TestSteerInterruptsStreamingTurn(t *testing.T) {
	l := &steerTestLLM{started: make(chan struct{})}
	a, _ := setup(t, l)
	var (
		mu     sync.Mutex
		events []Event
	)
	done := make(chan error, 1)
	go func() {
		done <- a.Run(context.Background(), "s", "first prompt", func(e Event) {
			mu.Lock()
			events = append(events, e)
			mu.Unlock()
		})
	}()
	<-l.started
	if !a.Steer("s", SteerInput{Prompt: "change course"}) {
		t.Fatal("steer was not accepted")
	}
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	if a.Steer("s", SteerInput{Prompt: "late"}) {
		t.Fatal("steer accepted after run ended")
	}

	mu.Lock()
	var types []string
	for _, e := range events {
		types = append(types, e.Type)
	}
	mu.Unlock()
	joined := strings.Join(types, ",")
	if !strings.Contains(joined, "steer_applied") || !strings.Contains(joined, "turn_done") {
		t.Fatalf("events: %s", joined)
	}

	rows, err := a.Store.Messages(context.Background(), "s", 0)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, r := range rows {
		roles = append(roles, r.Role+":"+r.Text)
	}
	want := []string{
		"user:first prompt",
		"assistant:partial ",
		"user:change course",
		"assistant:steered answer",
	}
	if strings.Join(roles, "|") != strings.Join(want, "|") {
		t.Fatalf("messages:\n got %v\nwant %v", roles, want)
	}
	calls := l.snapshot()
	if len(calls) != 2 {
		t.Fatalf("llm calls: %d", len(calls))
	}
	found := false
	for _, m := range calls[1] {
		if m.Role == schemas.ChatMessageRoleUser && unstamped(m) == "change course" {
			found = true
		}
	}
	if !found {
		t.Fatal("steering message missing from follow-up model request")
	}
}

type steerOnToolWorkspace struct {
	*fakeWorkspace
	a       *Agent
	steered bool
}

func (w *steerOnToolWorkspace) ExecStream(ctx context.Context, req ipc.ExecRequest, on func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	if !w.steered {
		w.steered = true
		if !w.a.Steer("s", SteerInput{Prompt: "after tool completes"}) {
			return ipc.ExecChunk{}, errors.New("steer rejected during tool")
		}
	}
	return w.fakeWorkspace.ExecStream(ctx, req, on)
}

func TestSteerPossiblyDuringTool(t *testing.T) {
	l := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"echo hi"}`),
		{Text: "tool then steer done", TokensIn: 5, TokensOut: 2},
	}}
	a, ws := setup(t, l)
	wrapped := &steerOnToolWorkspace{fakeWorkspace: ws, a: a}
	a.Workspace = wrapped
	var (
		mu     sync.Mutex
		events []Event
	)
	err := a.Run(context.Background(), "s", "run a command", func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if !wrapped.steered {
		t.Fatal("steer not attempted during tool")
	}
	mu.Lock()
	seenSteer := false
	for _, e := range events {
		if e.Type == "steer_applied" {
			seenSteer = true
		}
	}
	mu.Unlock()
	if !seenSteer {
		t.Fatal("missing steer_applied event")
	}
	l.mu.Lock()
	calls := make([][]schemas.ChatMessage, len(l.calls))
	copy(calls, l.calls)
	l.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("llm calls: %d", len(calls))
	}
	var roles []string
	for _, m := range calls[1] {
		roles = append(roles, string(m.Role))
	}
	if got := strings.Join(roles, ","); got != "system,user,assistant,tool,user" {
		t.Fatalf("follow-up roles: %s", got)
	}
	last := calls[1][len(calls[1])-1]
	if txt := messageText(last); !strings.HasPrefix(txt, "[") || !strings.HasSuffix(txt, "Z] after tool completes") {
		t.Fatalf("steering prompt: %q", messageText(last))
	}
	rows, err := a.Store.Messages(context.Background(), "s", 0)
	if err != nil {
		t.Fatal(err)
	}
	roles = nil
	for _, r := range rows {
		roles = append(roles, r.Role)
	}
	if got := strings.Join(roles, ","); got != "user,assistant,tool,user,assistant" {
		t.Fatalf("message roles: %s", got)
	}
	if rows[0].Text != "run a command" || !strings.HasPrefix(rows[2].Text, "ran: echo hi") || rows[3].Text != "after tool completes" || rows[4].Text != "tool then steer done" {
		t.Fatalf("messages: %+v", rows)
	}
}

func TestRunRejectsDuplicateSession(t *testing.T) {
	l := &steerTestLLM{started: make(chan struct{})}
	a, _ := setup(t, l)
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background(), "s", "one", func(Event) {}) }()
	<-l.started
	if err := a.Run(context.Background(), "s", "two", func(Event) {}); !errors.Is(err, ErrTurnAlreadyRunning) {
		t.Fatalf("duplicate run error: %v", err)
	}
	if !a.Steer("s", SteerInput{Prompt: "steer"}) {
		t.Fatal("steer rejected")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// selfSteeringLLM steers its own session on every call, simulating a user who
// keeps sending messages faster than the model can answer.
type selfSteeringLLM struct {
	a     *Agent
	mu    sync.Mutex
	calls int
}

func (l *selfSteeringLLM) StreamTurn(context.Context, string, string, []schemas.ChatMessage, []schemas.ChatTool, func(string)) (llm.Turn, error) {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	l.a.Steer("s", SteerInput{Prompt: "one more thing"})
	return llm.Turn{Text: "ok"}, nil
}

func TestSteerRestartsAreCapped(t *testing.T) {
	l := &selfSteeringLLM{}
	a, _ := setup(t, l)
	l.a = a
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background(), "s", "start", func(Event) {}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("turn never ended under continuous steering")
	}
	maxSteps := a.Config.Load().MaxSteps
	l.mu.Lock()
	defer l.mu.Unlock()
	if want := maxSteps + maxSteerRestarts; l.calls != want {
		t.Fatalf("LLM calls = %d, want %d", l.calls, want)
	}
}

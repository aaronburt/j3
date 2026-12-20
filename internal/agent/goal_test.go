package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

// goalLLM works forever (tool calls) until finishAfter main steps, and answers
// the cap classifier from verdicts.
type goalLLM struct {
	mu          sync.Mutex
	steps       int
	finishAfter int
	verdicts    []string
	asked       int
}

func (l *goalLLM) StreamTurn(_ context.Context, _, _ string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, _ func(string)) (llm.Turn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Contains(messageText(msgs[0]), "supervise a long-running") {
		v := `{"decision":"stop","reason":"out of verdicts"}`
		if l.asked < len(l.verdicts) {
			v = l.verdicts[l.asked]
		}
		l.asked++
		return llm.Turn{Text: v}, nil
	}
	l.steps++
	if l.steps > l.finishAfter {
		return llm.Turn{Text: "done"}, nil
	}
	return toolTurn("c", "file_write", `{"path":"/workspace/a","content":"x"}`), nil
}

func runGoal(t *testing.T, l *goalLLM, rc config.RuntimeConfig) []Event {
	t.Helper()
	a, _ := setup(t, l)
	a.Config = config.NewHolder(&rc)
	h, err := a.BeginTurn("s")
	if err != nil {
		t.Fatal(err)
	}
	var events []Event
	if err := a.RunGoal(context.Background(), h, "build it", nil, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	return events
}

func countType(events []Event, typ string) int {
	n := 0
	for _, e := range events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func TestGoalExtendsPastConfiguredCap(t *testing.T) {
	l := &goalLLM{finishAfter: 6, verdicts: []string{`{"decision":"continue","reason":"progressing"}`, `{"decision":"continue","reason":"still going"}`}}
	events := runGoal(t, l, config.RuntimeConfig{MaxSteps: 2, GoalSteps: 3, GoalExtendSteps: 2, GoalMaxExtensions: 5})
	if got := countType(events, "goal_extended"); got != 2 {
		t.Fatalf("extensions = %d, want 2", got)
	}
	if countType(events, "error") != 0 || countType(events, "turn_done") != 1 {
		t.Fatalf("unexpected events: %+v", events)
	}
	if l.steps != 7 {
		t.Fatalf("steps = %d, want 7", l.steps)
	}
}

func TestGoalStopsWhenClassifierDeclines(t *testing.T) {
	l := &goalLLM{finishAfter: 100}
	events := runGoal(t, l, config.RuntimeConfig{GoalSteps: 3})
	if l.steps != 3 || countType(events, "goal_extended") != 0 {
		t.Fatalf("steps=%d events=%+v", l.steps, events)
	}
	if countType(events, "error") != 1 || countType(events, "turn_done") != 1 {
		t.Fatalf("events: %+v", events)
	}
}

func TestGoalRespectsMaxExtensions(t *testing.T) {
	l := &goalLLM{finishAfter: 100, verdicts: []string{`{"decision":"continue"}`, `{"decision":"continue"}`, `{"decision":"continue"}`}}
	runGoal(t, l, config.RuntimeConfig{GoalSteps: 2, GoalExtendSteps: 2, GoalMaxExtensions: 2})
	if l.steps != 6 || l.asked != 2 {
		t.Fatalf("steps=%d asked=%d, want 6 and 2", l.steps, l.asked)
	}
}

func TestGoalLimitsDefaults(t *testing.T) {
	s, e, m := (&config.RuntimeConfig{}).GoalLimits()
	if s != 50 || e != 10 || m != 10 {
		t.Fatalf("defaults %d %d %d", s, e, m)
	}
}

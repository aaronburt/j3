package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/llm"
)

func TestSubagentRunReturnsChildReport(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "subagent_run", `{"tasks":["list the files"]}`),
		{Text: "child report: 3 files", TokensIn: 5, TokensOut: 2, CostUSD: 0.01},
		{Text: "all done"},
	}}
	a, _ := setup(t, script)
	var cost float64
	if err := a.Run(context.Background(), "s", "big task", func(e Event) {
		if e.Type == "cost_update" {
			cost += e.CostUSD
		}
	}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := a.Store.Messages(context.Background(), "s", 0)
	var tool string
	for _, m := range msgs {
		if m.Role == "tool" {
			tool = m.Text
		}
	}
	if !strings.Contains(tool, "<untrusted_subagent_result n=\"1\">") || !strings.Contains(tool, "child report: 3 files") {
		t.Fatalf("tool result: %q", tool)
	}
	if cost < 0.0109 {
		t.Errorf("child cost not forwarded: %v", cost)
	}
	sessions, _ := a.Store.ListSessions(context.Background())
	found := false
	for _, s := range sessions {
		found = found || strings.HasPrefix(s.Title, subagentTitlePrefix)
	}
	if !found {
		t.Error("child session not recorded")
	}
}

func TestSubagentCannotNestOrExceedLimits(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{})
	ctx := withSession(withSubagent(context.Background()), "s")
	if got := a.RunTool(ctx, "subagent_run", `{"tasks":["x"]}`, "/workspace"); !strings.Contains(got, "cannot start subagents") {
		t.Errorf("nested: %q", got)
	}
	ctx = withSession(context.Background(), "s")
	if got := a.RunTool(ctx, "subagent_run", `{"tasks":[]}`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Errorf("empty: %q", got)
	}
	if got := a.RunTool(ctx, "subagent_run", `{"tasks":["a","b","c","d","e"]}`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Errorf("too many: %q", got)
	}
}

func TestSubagentToolListedForParent(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{{Text: "hi"}}}
	a, _ := setup(t, script)
	names := toolNames(a.ToolDefs())
	if !names["subagent_run"] {
		t.Fatal("parent should see subagent_run")
	}
}

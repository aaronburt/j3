package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

func brainTestAgent(t *testing.T) *Agent {
	t.Helper()
	a, _ := setup(t, &scriptedLLM{})
	a.Brain = &Brain{Dir: t.TempDir()}
	return a
}

func TestBrainToolsUnavailable(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{})
	cases := []struct {
		name string
		args string
	}{
		{"memory_read", "{}"},
		{"memory_append", `{"text":"x"}`},
		{"memory_replace", `{"old_text":"a","new_text":"b"}`},
		{"memory_read", `{"topic":"demo"}`},
		{"memory_move", `{"text":"a","topic":"demo"}`},
		{"skill_load", `{"name":"demo"}`},
		{"skill_save", `{"name":"demo","description":"d","body":"b"}`},
	}
	for _, tc := range cases {
		if got := a.RunTool(context.Background(), tc.name, tc.args, "/workspace"); got != "error: memory is not available" {
			t.Errorf("%s: got %q", tc.name, got)
		}
	}
}

func TestMemoryTools(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	if got := a.RunTool(ctx, "memory_read", `{}`, "/workspace"); got != "" {
		t.Fatalf("empty read: %q", got)
	}
	if got := a.RunTool(ctx, "memory_append", `{"text":"alpha fact"}`, "/workspace"); got != "appended" {
		t.Fatalf("append: %q", got)
	}
	if got := a.RunTool(ctx, "memory_append", `{"text":"beta fact"}`, "/workspace"); got != "appended" {
		t.Fatalf("append: %q", got)
	}
	if got := a.RunTool(ctx, "memory_read", `{}`, "/workspace"); got != "alpha fact\nbeta fact" {
		t.Fatalf("read: %q", got)
	}
	if got := a.RunTool(ctx, "memory_replace", `{"old_text":"beta","new_text":"gamma"}`, "/workspace"); got != "replaced" {
		t.Fatalf("replace: %q", got)
	}
	if got := a.RunTool(ctx, "memory_read", `{}`, "/workspace"); got != "alpha fact\ngamma fact" {
		t.Fatalf("read after replace: %q", got)
	}
	if got := a.RunTool(ctx, "memory_replace", `{"old_text":"absent","new_text":"x"}`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("replace missing: %q", got)
	}
	if got := a.RunTool(ctx, "memory_append", `{bad`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("bad args: %q", got)
	}
	if err := a.Brain.SetMemory(strings.Repeat("x", MemoryCap)); err != nil {
		t.Fatal(err)
	}
	if got := a.RunTool(ctx, "memory_append", `{"text":"y"}`, "/workspace"); got != "appended; MEMORY.md is over 8 KB, move details into topics with memory_move" {
		t.Fatalf("append over cap: %q", got)
	}
	if err := a.Brain.SetMemory(strings.Repeat("a", MemoryCap-3) + "OLD"); err != nil {
		t.Fatal(err)
	}
	if got := a.RunTool(ctx, "memory_replace", `{"old_text":"OLD","new_text":"REPLACED!"}`, "/workspace"); got != "replaced; MEMORY.md is over 8 KB, move details into topics with memory_move" {
		t.Fatalf("replace over cap: %q", got)
	}
}

func TestMemoryReadTruncates(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	long := strings.Repeat("h", headBytes) + strings.Repeat("m", 50000) + strings.Repeat("t", tailBytes)
	if err := a.Brain.SetMemory(long); err != nil {
		t.Fatal(err)
	}
	got := a.RunTool(ctx, "memory_read", `{}`, "/workspace")
	if !strings.Contains(got, "50000 bytes omitted") || !strings.HasPrefix(got, strings.Repeat("h", headBytes)) || !strings.HasSuffix(got, strings.Repeat("t", tailBytes)) {
		t.Fatalf("not truncated: len %d", len(got))
	}
}

func TestSkillTools(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	if got := a.RunTool(ctx, "skill_save", `{"name":"deploy","description":"Ship the service","body":"step one\nstep two\n"}`, "/workspace"); got != "saved skill deploy" {
		t.Fatalf("save: %q", got)
	}
	got := a.RunTool(ctx, "skill_load", `{"name":"deploy"}`, "/workspace")
	want := "---\nname: deploy\ndescription: Ship the service\n---\nstep one\nstep two\n"
	if got != want {
		t.Fatalf("load: %q want %q", got, want)
	}
	if got := a.RunTool(ctx, "skill_load", `{"name":"missing"}`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("missing: %q", got)
	}
	if got := a.RunTool(ctx, "skill_save", `{"name":"../escape","description":"d","body":"b"}`, "/workspace"); got != "error: invalid skill name" {
		t.Fatalf("bad name: %q", got)
	}
	if got := a.RunTool(ctx, "skill_save", `{"name":"ok","description":"two\nlines","body":"b"}`, "/workspace"); got != "error: invalid skill description" {
		t.Fatalf("bad desc: %q", got)
	}
	if got := a.RunTool(ctx, "skill_save", `{bad`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("bad args: %q", got)
	}
	long := "head" + strings.Repeat("x", 50000) + "tail"
	if got := a.RunTool(ctx, "skill_save", fmt.Sprintf(`{"name":"big","description":"d","body":%q}`, long), "/workspace"); got != "saved skill big" {
		t.Fatalf("save big: %q", got)
	}
	if got := a.RunTool(ctx, "skill_load", `{"name":"big"}`, "/workspace"); !strings.Contains(got, "bytes omitted") {
		t.Fatalf("big skill not truncated: %d", len(got))
	}
}

func TestSessionSearchTool(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	if got := a.RunTool(ctx, "session_search", `{"query":"quasar"}`, "/workspace"); got != "no matches" {
		t.Fatalf("empty search: %q", got)
	}
	if err := a.Store.CreateSession(ctx, store.Session{ID: "other", Title: "Other", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	id, err := a.Store.AddMessage(ctx, store.Message{SessionID: "other", Role: "assistant", Text: "the quasar deployment failed on Tuesday"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.AddMessage(ctx, store.Message{SessionID: "s", Role: "user", Text: "unrelated note"}); err != nil {
		t.Fatal(err)
	}
	got := a.RunTool(ctx, "session_search", `{"query":"quasar deployment"}`, "/workspace")
	prefix := fmt.Sprintf("session other message %d: ", id)
	if !strings.Contains(got, prefix) || !strings.Contains(got, "quasar") {
		t.Fatalf("search: %q", got)
	}
	if strings.Contains(got, "unrelated") {
		t.Fatalf("matched unrelated message: %q", got)
	}
	if got := a.RunTool(ctx, "session_search", `{"query":"quasarzebra"}`, "/workspace"); got != "no matches" {
		t.Fatalf("phrase search: %q", got)
	}
	for _, q := range []string{`{"query":"\""}`, `{"query":"*"}`, `{"query":"quasar OR zebra"}`} {
		if got := a.RunTool(ctx, "session_search", q, "/workspace"); strings.HasPrefix(got, "error:") {
			t.Errorf("query %s errored: %q", q, got)
		}
	}
	if got := a.RunTool(ctx, "session_search", `{"query":"   "}`, "/workspace"); got != "error: query must not be empty" {
		t.Fatalf("blank query: %q", got)
	}
	if got := a.RunTool(ctx, "session_search", `{bad`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("bad args: %q", got)
	}
}

func TestSessionSearchUnavailableStore(t *testing.T) {
	a := &Agent{}
	if got := a.RunTool(context.Background(), "session_search", `{"query":"quasar"}`, "/workspace"); got != "error: session search is not available" {
		t.Fatalf("got %q", got)
	}
}

func TestSessionSearchToolLimits(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	if err := a.Store.CreateSession(ctx, store.Session{ID: "other", Title: "Other", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if _, err := a.Store.AddMessage(ctx, store.Message{SessionID: "other", Role: "user", Text: fmt.Sprintf("nebula note %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(got string) int { return strings.Count(got, "session other message ") }
	if got := a.RunTool(ctx, "session_search", `{"query":"nebula"}`, "/workspace"); count(got) != 10 {
		t.Fatalf("default limit: %d", count(got))
	}
	if got := a.RunTool(ctx, "session_search", `{"query":"nebula","limit":-1}`, "/workspace"); count(got) != 10 {
		t.Fatalf("negative limit: %d", count(got))
	}
	if got := a.RunTool(ctx, "session_search", `{"query":"nebula","limit":3}`, "/workspace"); count(got) != 3 {
		t.Fatalf("limit 3: %d", count(got))
	}
	if got := a.RunTool(ctx, "session_search", `{"query":"nebula","limit":100}`, "/workspace"); count(got) != 20 {
		t.Fatalf("max limit: %d", count(got))
	}
}

func TestToolDefsIncludeBrainTools(t *testing.T) {
	names := make(map[string]bool)
	for _, d := range (&Agent{}).ToolDefs() {
		if d.Function == nil {
			t.Fatal("tool def without function")
		}
		names[d.Function.Name] = true
	}
	for _, name := range []string{"memory_read", "memory_append", "memory_replace", "memory_move", "skill_load", "skill_save", "session_search"} {
		if !names[name] {
			t.Errorf("missing tool def %s", name)
		}
	}
	if len(toolOrder) != len(toolTable) {
		t.Errorf("toolOrder has %d entries, toolTable has %d", len(toolOrder), len(toolTable))
	}
}

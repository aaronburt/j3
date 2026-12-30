package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

type scriptedLLM struct {
	mu    sync.Mutex
	turns []llm.Turn
	calls [][]schemas.ChatMessage
	refs  []string
	err   error
	// reviews answers the reviews of check-ins in order; without one left, the
	// check-in was right to stop. reviewed holds what each was given.
	reviews  []string
	reviewed []string
}

func (s *scriptedLLM) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if messageText(msgs[0]) == goalReviewPrompt {
		s.reviewed = append(s.reviewed, messageText(msgs[1]))
		text := `{"decision":"stop"}`
		if len(s.reviews) > 0 {
			text, s.reviews = s.reviews[0], s.reviews[1:]
		}
		return llm.Turn{Text: text}, nil
	}
	s.calls = append(s.calls, msgs)
	s.refs = append(s.refs, provider+"/"+model)
	if s.err != nil {
		return llm.Turn{}, s.err
	}
	t := s.turns[0]
	s.turns = s.turns[1:]
	if t.Text != "" {
		onDelta(t.Text)
	}
	return t, nil
}

type fakeWorkspace struct {
	files map[string]string
	raw   map[string][]byte
	ran   []string
	out   string // replaces a command's output when set
	argv  []string
}

func (f *fakeWorkspace) ExecStream(_ context.Context, req ipc.ExecRequest, on func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	f.ran = append(f.ran, req.Command)
	f.argv = req.Argv
	out := "ran: " + req.Command
	if f.out != "" {
		out = f.out
	}
	on(ipc.ExecChunk{Stream: ipc.StreamStdout, Data: out})
	code := 0
	return ipc.ExecChunk{Stream: ipc.StreamExit, ExitCode: &code, LogPath: "/tmp/jammy-outputs/x.log"}, nil
}
func (f *fakeWorkspace) FileRead(_ context.Context, r ipc.FileReadRequest) (ipc.FileReadResponse, error) {
	c, ok := f.files[r.Path]
	if !ok {
		return ipc.FileReadResponse{}, errors.New("no such file")
	}
	return ipc.FileReadResponse{Content: c, TotalLines: 1}, nil
}
func (f *fakeWorkspace) FileReadBytes(_ context.Context, r ipc.FileReadBytesRequest) ([]byte, error) {
	if f.raw != nil {
		if b, ok := f.raw[r.Path]; ok {
			return b, nil
		}
	}
	if c, ok := f.files[r.Path]; ok {
		return []byte(c), nil
	}
	return nil, errors.New("no such file")
}
func (f *fakeWorkspace) FileWrite(_ context.Context, r ipc.FileWriteRequest) error {
	if len(r.ContentBytes) > 0 {
		if f.raw == nil {
			f.raw = map[string][]byte{}
		}
		f.raw[r.Path] = append([]byte(nil), r.ContentBytes...)
		return nil
	}
	if f.files == nil {
		f.files = map[string]string{}
	}
	f.files[r.Path] = r.Content
	return nil
}
func (f *fakeWorkspace) FilePatch(context.Context, ipc.FilePatchRequest) error { return nil }
func (f *fakeWorkspace) FileSearch(context.Context, ipc.FileSearchRequest) (ipc.FileSearchResponse, error) {
	return ipc.FileSearchResponse{}, nil
}

func setup(t *testing.T, l LLM) (*Agent, *fakeWorkspace) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateSession(context.Background(), store.Session{ID: "s", Title: "t", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	ws := &fakeWorkspace{files: map[string]string{}}
	return &Agent{
		Store: st, LLM: l, Workspace: ws,
		Config:    config.NewHolder(&config.RuntimeConfig{}),
		Approvals: NewApprovals(),
	}, ws
}

func toolTurn(id, name, args string) llm.Turn {
	return llm.Turn{ToolCalls: []llm.ToolCall{{ID: id, Name: name, Arguments: args}}, TokensIn: 10, TokensOut: 2, CostUSD: 0.001}
}

func TestToolLoopPersistsAndReplays(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "file_write", `{"path":"/workspace/hello.py","content":"print(1)"}`),
		toolTurn("c2", "shell_exec", `{"command":"python3 hello.py"}`),
		{Text: "done", TokensIn: 20, TokensOut: 3, CostUSD: 0.002},
	}}
	a, ws := setup(t, script)
	var events []Event
	if err := a.Run(context.Background(), "s", "make hello.py", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if ws.files["/workspace/hello.py"] != "print(1)" || len(ws.ran) != 1 {
		t.Fatalf("workspace: %+v %v", ws.files, ws.ran)
	}
	var types []string
	for _, e := range events {
		types = append(types, e.Type)
	}
	want := "user_message,cost_update,tool_start,tool_output,tool_end,cost_update,tool_start,tool_output,tool_end,token_delta,cost_update,turn_done"
	if got := strings.Join(types, ","); got != want {
		t.Fatalf("events:\n got %s\nwant %s", got, want)
	}
	in, out, cost, _ := a.Store.SessionCost(context.Background(), "s")
	if in != 40 || out != 7 || cost < 0.0039 || cost > 0.0041 {
		t.Errorf("cost %d %d %v", in, out, cost)
	}

	script.turns = []llm.Turn{{Text: "again"}}
	if err := a.Run(context.Background(), "s", "second prompt", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	last := script.calls[len(script.calls)-1]
	var roles []string
	for _, m := range last {
		roles = append(roles, string(m.Role))
	}
	if got := strings.Join(roles, ","); got != "system,user,assistant,tool,assistant,tool,assistant,user" {
		t.Fatalf("replayed roles: %s", got)
	}
	asst := last[2]
	if asst.ChatAssistantMessage == nil || len(asst.ToolCalls) != 1 || *asst.ToolCalls[0].ID != "c1" || *asst.ToolCalls[0].Function.Name != "file_write" {
		t.Fatalf("assistant tool call not restored: %+v", asst)
	}
	tool := last[3]
	if tool.ChatToolMessage == nil || *tool.ToolCallID != "c1" || !strings.Contains(messageText(tool), "wrote") {
		t.Fatalf("tool message not restored: %+v", tool)
	}
}

func TestToolErrorsAreReturnedToModel(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{})
	if got := a.RunTool(context.Background(), "nope", "{}", "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Error(got)
	}
	if got := a.RunTool(context.Background(), "file_read", `{bad`, "/workspace"); !strings.HasPrefix(got, "error:") {
		t.Error(got)
	}
	if got := a.RunTool(context.Background(), "file_read", `{"path":"/missing"}`, "/workspace"); !strings.Contains(got, "no such file") {
		t.Error(got)
	}
}

type reasoningScriptedLLM struct {
	*scriptedLLM
	mu        sync.Mutex
	reasoning []string
}

func (r *reasoningScriptedLLM) StreamTurnWithReasoning(ctx context.Context, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	r.mu.Lock()
	r.reasoning = append(r.reasoning, reasoning)
	r.mu.Unlock()
	return r.scriptedLLM.StreamTurn(ctx, provider, model, msgs, tools, onDelta)
}

func TestRunUsesReasoningEffort(t *testing.T) {
	script := &reasoningScriptedLLM{scriptedLLM: &scriptedLLM{turns: []llm.Turn{{Text: "ok"}}}}
	a, _ := setup(t, script)
	a.Config = config.NewHolder(&config.RuntimeConfig{ReasoningEffort: "high"})
	if err := a.Run(context.Background(), "s", "hi", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(script.reasoning) != 1 || script.reasoning[0] != "high" {
		t.Fatalf("reasoning calls %v", script.reasoning)
	}
	if len(script.calls) != 1 {
		t.Fatalf("calls %d", len(script.calls))
	}
	system := messageText(script.calls[0][0])
	if !strings.Contains(system, "Current model: p/m") || !strings.Contains(system, "Reasoning effort: high") {
		t.Fatalf("system prompt: %s", system)
	}
}

func TestRunAutoReasoningUsesProviderDefault(t *testing.T) {
	script := &reasoningScriptedLLM{scriptedLLM: &scriptedLLM{turns: []llm.Turn{{Text: "ok"}}}}
	a, _ := setup(t, script)
	a.Config = config.NewHolder(&config.RuntimeConfig{ReasoningEffort: "auto"})
	if err := a.Run(context.Background(), "s", "hi", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(script.reasoning) != 0 {
		t.Fatalf("auto mode sent explicit reasoning: %v", script.reasoning)
	}
	if len(script.calls) != 1 || !strings.Contains(messageText(script.calls[0][0]), "Reasoning effort: auto (provider default)") {
		t.Fatalf("system prompt: %+v", script.calls)
	}
}

func toolTurns(n int) []llm.Turn {
	var turns []llm.Turn
	for range n {
		turns = append(turns, toolTurn("", "shell_exec", `{"command":"true"}`))
	}
	return turns
}

func TestMaxSteps(t *testing.T) {
	a, ws := setup(t, &scriptedLLM{turns: toolTurns(10)})
	var last Event
	if err := a.RunHeadless(context.Background(), "s", "loop", 5, func(e Event) { last = e }); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 5 || last.Type != "turn_done" {
		t.Fatalf("ran %d, last %+v", len(ws.ran), last)
	}
}

func TestChatTurnRunsUntilFinished(t *testing.T) {
	a, ws := setup(t, &scriptedLLM{turns: append(toolTurns(60), llm.Turn{Text: "done"})})
	var errs []string
	if err := a.Run(context.Background(), "s", "research it", func(e Event) {
		if e.Type == "error" {
			errs = append(errs, e.Text)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 60 || len(errs) != 0 {
		t.Fatalf("ran %d, errors %q", len(ws.ran), errs)
	}
}

func TestCancelAndLLMError(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{err: context.Canceled})
	if err := a.Run(context.Background(), "s", "x", func(Event) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	msgs, _ := a.Store.Messages(context.Background(), "s", 0)
	if len(msgs) != 1 || msgs[0].Role != "user" {
		t.Fatalf("user prompt must persist: %+v", msgs)
	}
}

func TestCompaction(t *testing.T) {
	big := strings.Repeat("x", 4000)
	var turns []llm.Turn
	for i := 0; i < 5; i++ {
		turns = append(turns, llm.Turn{Text: big})
	}
	script := &scriptedLLM{turns: turns}
	a, _ := setup(t, script)
	for i := 0; i < 5; i++ {
		if err := a.Run(context.Background(), "s", big, func(Event) {}); err != nil {
			t.Fatal(err)
		}
	}
	a.ContextTokens = 3000
	script.mu.Lock()
	script.turns = []llm.Turn{{Text: "SUMMARY"}, {Text: "final"}}
	script.mu.Unlock()
	if err := a.Run(context.Background(), "s", big, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	sess, _ := a.Store.GetSession(context.Background(), "s")
	if sess.CompactionSummary != "SUMMARY" || sess.CompactedBeforeID == 0 {
		t.Fatalf("%+v", sess)
	}
	last := script.calls[len(script.calls)-1]
	if !strings.Contains(messageText(last[0]), "SUMMARY") {
		t.Error("summary missing from system prompt")
	}
	if len(last) > keepMessages+3 {
		t.Errorf("history not trimmed: %d messages", len(last))
	}
	if last[1].Role != schemas.ChatMessageRoleUser {
		t.Errorf("history must start at a user message, got %s", last[1].Role)
	}
}

type limitScriptedLLM struct {
	*scriptedLLM
	limit int
	err   error
}

func (l *limitScriptedLLM) ModelContextLimit(context.Context, string, string) (int, error) {
	return l.limit, l.err
}

func TestContextInfoUsesProviderLimitAndCompactionSetting(t *testing.T) {
	a, _ := setup(t, &limitScriptedLLM{scriptedLLM: &scriptedLLM{}, limit: 1000000})
	limit, compact := a.ContextInfo(context.Background(), "p", "m")
	if limit != 1000000 || compact != 750000 {
		t.Fatalf("default info = %d %d", limit, compact)
	}
	a.Config = config.NewHolder(&config.RuntimeConfig{CompactLimit: 400000})
	limit, compact = a.ContextInfo(context.Background(), "p", "m")
	if limit != 1000000 || compact != 400000 {
		t.Fatalf("configured info = %d %d", limit, compact)
	}
	a.Config = config.NewHolder(&config.RuntimeConfig{CompactLimit: 2000000})
	limit, compact = a.ContextInfo(context.Background(), "p", "m")
	if limit != 1000000 || compact != 1000000 {
		t.Fatalf("capped info = %d %d", limit, compact)
	}
	failing, _ := setup(t, &limitScriptedLLM{scriptedLLM: &scriptedLLM{}, err: errors.New("no listing")})
	limit, compact = failing.ContextInfo(context.Background(), "p", "m")
	if limit != fallbackContextToks || compact != int(float64(fallbackContextToks)*compactThreshold) {
		t.Fatalf("fallback info = %d %d", limit, compact)
	}
}

func TestCompactionUsesConfiguredLimit(t *testing.T) {
	big := strings.Repeat("x", 4000)
	var turns []llm.Turn
	for i := 0; i < 5; i++ {
		turns = append(turns, llm.Turn{Text: big})
	}
	script := &limitScriptedLLM{scriptedLLM: &scriptedLLM{turns: turns}, limit: 1000000}
	a, _ := setup(t, script)
	for i := 0; i < 5; i++ {
		if err := a.Run(context.Background(), "s", big, func(Event) {}); err != nil {
			t.Fatal(err)
		}
	}
	a.Config = config.NewHolder(&config.RuntimeConfig{CompactLimit: 3000})
	script.mu.Lock()
	script.turns = []llm.Turn{{Text: "SUMMARY"}, {Text: "final"}}
	script.mu.Unlock()
	if err := a.Run(context.Background(), "s", big, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	sess, _ := a.Store.GetSession(context.Background(), "s")
	if sess.CompactionSummary != "SUMMARY" || sess.CompactedBeforeID == 0 {
		t.Fatalf("%+v", sess)
	}
}

func TestTruncate(t *testing.T) {
	short := strings.Repeat("a", 100)
	if Truncate(short) != short {
		t.Error("short changed")
	}
	long := strings.Repeat("h", headBytes) + strings.Repeat("m", 50000) + strings.Repeat("t", tailBytes)
	got := Truncate(long)
	if !strings.HasPrefix(got, strings.Repeat("h", headBytes)) || !strings.HasSuffix(got, strings.Repeat("t", tailBytes)) || !strings.Contains(got, "50000 bytes omitted") {
		t.Error("truncate shape")
	}
}

func titledSession(t *testing.T, a *Agent, id, title string) {
	t.Helper()
	if err := a.Store.CreateSession(context.Background(), store.Session{ID: id, Title: title, Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoTitleFirstPromptRenames(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{{Text: "hello"}}})
	titledSession(t, a, "auto", "New session")
	var events []Event
	if err := a.Run(context.Background(), "auto", "  first   prompt  ", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	sess, err := a.Store.GetSession(context.Background(), "auto")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "first prompt" {
		t.Fatalf("title %q", sess.Title)
	}
	found := false
	for _, e := range events {
		if e.Type == "session_updated" {
			if e.SessionID != "auto" || e.Text != "first prompt" {
				t.Fatalf("bad event %+v", e)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing session_updated event")
	}
}

func TestAutoTitleSecondPromptDoesNotRename(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{{Text: "one"}, {Text: "two"}}})
	titledSession(t, a, "auto", "New session")
	if err := a.Run(context.Background(), "auto", "first prompt", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), "auto", "second prompt", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	sess, err := a.Store.GetSession(context.Background(), "auto")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "first prompt" {
		t.Fatalf("title %q", sess.Title)
	}
}

func TestAutoTitleKeepsUserTitle(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{{Text: "hello"}}})
	titledSession(t, a, "named", "My chat")
	var events []Event
	if err := a.Run(context.Background(), "named", "first prompt", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	sess, err := a.Store.GetSession(context.Background(), "named")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "My chat" {
		t.Fatalf("title %q", sess.Title)
	}
	for _, e := range events {
		if e.Type == "session_updated" {
			t.Fatalf("unexpected event %+v", e)
		}
	}
}

func TestAutoTitleFormatting(t *testing.T) {
	multibyte := strings.Repeat("é", 70)
	cases := []struct {
		name   string
		prompt string
		want   string
	}{
		{"multiline", "line one\nline two\r\n\tline three", "line one line two line three"},
		{"long ascii", strings.Repeat("a", 80), strings.Repeat("a", 60)},
		{"long multibyte", multibyte, strings.Repeat("é", 60)},
		{"exactly sixty", strings.Repeat("b", 60), strings.Repeat("b", 60)},
		{"whitespace only", " \n\t ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := autoTitle(tc.prompt)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("invalid utf8 %q", got)
			}
			if n := utf8.RuneCountInString(got); n > autoTitleRunes {
				t.Fatalf("%d runes", n)
			}
		})
	}
}

func TestToolDefsMarshal(t *testing.T) {
	b, err := json.Marshal((&Agent{}).ToolDefs())
	if err != nil || !strings.Contains(string(b), `"shell_exec"`) {
		t.Fatalf("%v %s", err, b)
	}
}

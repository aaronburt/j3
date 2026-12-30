package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func approvalAgent(t *testing.T, l LLM, rc *config.RuntimeConfig) (*Agent, *fakeWorkspace) {
	t.Helper()
	a, ws := setup(t, l)
	if rc == nil {
		rc = &config.RuntimeConfig{}
	}
	a.Config = config.NewHolder(rc)
	a.Brain = &Brain{Dir: t.TempDir()}
	return a, ws
}

func startRun(ctx context.Context, a *Agent, prompt string) (<-chan Event, <-chan error) {
	return startRunOn(ctx, a, "s", prompt)
}

func startRunOn(ctx context.Context, a *Agent, sessionID, prompt string) (<-chan Event, <-chan error) {
	events := make(chan Event, 64)
	errs := make(chan error, 1)
	go func() {
		errs <- a.Run(ctx, sessionID, prompt, func(e Event) { events <- e })
	}()
	return events, errs
}

func waitEvent(t *testing.T, events <-chan Event, typ string) Event {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == typ {
				return e
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", typ)
			return Event{}
		}
	}
}

func waitErr(t *testing.T, errs <-chan error) error {
	t.Helper()
	select {
	case err := <-errs:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run")
		return nil
	}
}

func toolMessages(t *testing.T, a *Agent) []store.Message {
	return toolMessagesFor(t, a, "s")
}

func toolMessagesFor(t *testing.T, a *Agent, sessionID string) []store.Message {
	t.Helper()
	msgs, err := a.Store.Messages(context.Background(), sessionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			out = append(out, m)
		}
	}
	return out
}

func TestPolicy(t *testing.T) {
	rc := &config.RuntimeConfig{}
	for _, name := range []string{"shell_exec", "file_read", "file_write", "file_patch", "file_search", "memory_read", "skill_load", "session_search", "web_search"} {
		if got := rc.Policy(name); got != "auto" {
			t.Errorf("%s: got %q want auto", name, got)
		}
	}
	for _, name := range []string{"memory_append", "memory_replace", "memory_move", "skill_save", "web_fetch", "mcp_tool", "mcp__server__tool", ""} {
		if got := rc.Policy(name); got != "ask" {
			t.Errorf("%s: got %q want ask", name, got)
		}
	}
	rc.Approvals = map[string]string{
		"memory_append": "auto",
		"web_fetch":     "auto",
		"shell_exec":    "deny",
		"file_read":     "ask",
		"skill_save":    "bogus",
	}
	cases := map[string]string{
		"memory_append":  "auto",
		"web_fetch":      "auto",
		"shell_exec":     "deny",
		"file_read":      "ask",
		"skill_save":     "ask",
		"memory_replace": "ask",
		"mcp_tool":       "ask",
	}
	for name, want := range cases {
		if got := rc.Policy(name); got != want {
			t.Errorf("override %s: got %q want %q", name, got, want)
		}
	}
}

func TestPolicyInvalidDefaultFailsClosed(t *testing.T) {
	rc := &config.RuntimeConfig{}
	if got := rc.Policy("shell_exec"); got != "auto" {
		t.Fatalf("default shell_exec: got %q want auto", got)
	}
	var nilRC *config.RuntimeConfig
	if got := nilRC.Policy("shell_exec"); got != "auto" {
		t.Fatalf("nil shell_exec: got %q want auto", got)
	}
	original := config.DefaultApprovals["shell_exec"]
	config.DefaultApprovals["shell_exec"] = "bogus"
	defer func() { config.DefaultApprovals["shell_exec"] = original }()
	if got := rc.Policy("shell_exec"); got != "ask" {
		t.Fatalf("invalid default: got %q want ask", got)
	}
}

func TestApprovalPreview(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"memory_append", `{"text":"hello world"}`, "hello world"},
		{"memory_replace", `{"old_text":"old","new_text":"new"}`, "- old\n+ new"},
		{"memory_append", `{"text":"one\ntwo","topic":"trip","description":"Japan trip"}`, "Topic: trip\nAbout: Japan trip\n\none\ntwo"},
		{"memory_replace", `{"old_text":"old","new_text":"new","topic":"trip"}`, "Topic: trip\n\n- old\n+ new"},
		{"memory_move", `{"text":"one","topic":"trip"}`, "Topic: trip\n\none"},
		{"skill_save", `{"name":"deploy","description":"Ship it","body":"line one\nline two"}`, "deploy\nShip it\n\nline one\nline two"},
		{"shell_exec", `{"command":"ls"}`, `{"command":"ls"}`},
		{"web_fetch", `{"url":"https://example.com/a?b=c"}`, `https://example.com/a?b=c`},
		{"web_fetch", `{bad`, `{bad`},
		{"memory_append", `{bad`, `{bad`},
	}
	for _, tc := range cases {
		got := approvalPreview(llm.ToolCall{ID: "c", Name: tc.name, Arguments: tc.args})
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestApprovalPreviewFull(t *testing.T) {
	long := strings.Repeat("full preview line\n", 1200)
	oldText := "old-" + long
	newText := "new-" + long
	memoryAppend := fmt.Sprintf(`{"text":%q}`, long)
	if got := approvalPreview(llm.ToolCall{ID: "c", Name: "memory_append", Arguments: memoryAppend}); got != long {
		t.Fatalf("memory_append preview len %d, want %d", len(got), len(long))
	}
	memoryReplace := fmt.Sprintf(`{"old_text":%q,"new_text":%q}`, oldText, newText)
	wantReplace := "- " + oldText + "\n+ " + newText
	if got := approvalPreview(llm.ToolCall{ID: "c", Name: "memory_replace", Arguments: memoryReplace}); got != wantReplace {
		t.Fatalf("memory_replace preview len %d, want %d", len(got), len(wantReplace))
	}
	skillSave := fmt.Sprintf(`{"name":"deploy","description":"Ship it","body":%q}`, long)
	wantSkill := "deploy\nShip it\n\n" + long
	if got := approvalPreview(llm.ToolCall{ID: "c", Name: "skill_save", Arguments: skillSave}); got != wantSkill {
		t.Fatalf("skill_save preview len %d, want %d", len(got), len(wantSkill))
	}
	fetchURL := "https://example.com/" + strings.Repeat("a", 9000)
	fetchArgs := fmt.Sprintf(`{"url":%q,"headers":{"x":"%s"}}`, fetchURL, strings.Repeat("b", 9000))
	if got := approvalPreview(llm.ToolCall{ID: "c", Name: "web_fetch", Arguments: fetchArgs}); got != fetchURL {
		t.Fatalf("web_fetch preview len %d, want %d", len(got), len(fetchURL))
	}
}

func TestApprovalApproveMemory(t *testing.T) {
	full := strings.Repeat("full-memory-text ", 1000)
	args := fmt.Sprintf(`{"text":%q}`, full)
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", args),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "remember")
	req := waitEvent(t, events, "approval_required")
	if req.SessionID != "s" || req.ToolCallID == "" || req.ToolCallID == "c1" || req.Name != "memory_append" || req.Arguments != args || req.Text != full {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply(req.ToolCallID, true) {
		t.Fatal("reply not accepted")
	}
	if a.Approvals.Reply(req.ToolCallID, false) {
		t.Fatal("second reply accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != full {
		t.Fatalf("memory len %d err %v, want %d", len(mem), err, len(full))
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || !strings.HasPrefix(tools[0].Text, "appended") || tools[0].ToolCallID != "c1" {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalDenyUser(t *testing.T) {
	args := `{"text":"do not save this"}`
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", args),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "remember")
	req := waitEvent(t, events, "approval_required")
	if req.Text != "do not save this" || req.ToolCallID == "" || req.ToolCallID == "c1" {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply(req.ToolCallID, false) {
		t.Fatal("deny reply not accepted")
	}
	if a.Approvals.Reply(req.ToolCallID, true) {
		t.Fatal("reply after deny accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "" {
		t.Fatalf("memory changed on deny: %q %v", mem, err)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by user" || tools[0].ToolCallID != "c1" {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalDenyPolicy(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"echo hi"}`),
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "deny"}}
	a, ws := approvalAgent(t, script, rc)
	var events []Event
	if err := a.Run(context.Background(), "s", "run", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 0 {
		t.Fatalf("denied tool ran: %v", ws.ran)
	}
	for _, e := range events {
		if e.Type == "approval_required" {
			t.Fatalf("deny policy asked for approval: %+v", e)
		}
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by policy" {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalUnknownToolAsks(t *testing.T) {
	args := `{"query":"x"}`
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "mcp_search", args),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "find")
	req := waitEvent(t, events, "approval_required")
	if req.Name != "mcp_search" || req.ToolCallID == "" || req.ToolCallID == "c1" || req.Arguments != args || req.Text != args {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply(req.ToolCallID, false) {
		t.Fatal("deny reply not accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by user" || tools[0].ToolCallID != "c1" {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalHeadless(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", `{"text":"nope"}`),
		toolTurn("c2", "shell_exec", `{"command":"echo ok"}`),
		{Text: "done"},
	}}
	a, ws := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var events []Event
	if err := a.RunHeadless(ctx, "s", "run", 5, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == "approval_required" {
			t.Fatalf("headless run asked for approval: %+v", e)
		}
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "" {
		t.Fatalf("headless memory changed: %q %v", mem, err)
	}
	if len(ws.ran) != 1 || ws.ran[0] != "echo ok" {
		t.Fatalf("workspace ran: %v", ws.ran)
	}
	tools := toolMessages(t, a)
	if len(tools) != 2 || tools[0].Text != "Denied: approval is not available in headless runs" || !strings.Contains(tools[1].Text, "ran: echo ok") {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalFastReplyDuringEvent(t *testing.T) {
	args := `{"text":"fast approval"}`
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", args),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	replied := false
	if err := a.Run(ctx, "s", "remember", func(e Event) {
		if e.Type == "approval_required" {
			replied = a.Approvals.Reply(e.ToolCallID, true)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !replied {
		t.Fatal("reply during approval_required was not accepted")
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "fast approval" {
		t.Fatalf("memory: %q %v", mem, err)
	}
}

func TestFallbackToolCallIDsUniquePerCall(t *testing.T) {
	script := &scriptedLLM{}
	a, _ := approvalAgent(t, script, nil)
	var ids []string
	for i := 0; i < 2; i++ {
		script.mu.Lock()
		script.turns = []llm.Turn{
			toolTurn("", "shell_exec", `{"command":"true"}`),
			{Text: "done"},
		}
		script.mu.Unlock()
		if err := a.Run(context.Background(), "s", "run", func(e Event) {
			if e.Type == "tool_start" {
				ids = append(ids, e.ToolCallID)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) != 2 || ids[0] == "" || ids[1] == "" || ids[0] == ids[1] {
		t.Fatalf("fallback ids not unique: %v", ids)
	}
}

func TestApprovalCancelWhileWaiting(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", `{"text":"never"}`),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithCancel(context.Background())
	events, errs := startRun(ctx, a, "wait")
	req := waitEvent(t, events, "approval_required")
	if req.ToolCallID == "" || req.ToolCallID == "c1" {
		t.Fatalf("approval event: %+v", req)
	}
	start := time.Now()
	cancel()
	err := waitErr(t, errs)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancel took %s", elapsed)
	}
	if a.Approvals.Reply(req.ToolCallID, true) {
		t.Fatal("cancelled approval is still pending")
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "" {
		t.Fatalf("memory changed after cancel: %q %v", mem, err)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Cancelled" || tools[0].ToolCallID != "c1" {
		t.Fatalf("tool messages after cancel: %+v", tools)
	}
}

func TestApprovalCancelRepairsHistoryForNextTurn(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "memory_append", `{"text":"never"}`),
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithCancel(context.Background())
	events, errs := startRun(ctx, a, "wait")
	req := waitEvent(t, events, "approval_required")
	if req.ToolCallID == "" {
		t.Fatalf("approval event: %+v", req)
	}
	cancel()
	if err := waitErr(t, errs); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v want context.Canceled", err)
	}
	script.mu.Lock()
	script.turns = []llm.Turn{{Text: "done"}}
	script.mu.Unlock()
	if err := a.Run(context.Background(), "s", "second", func(Event) {}); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	script.mu.Lock()
	calls := append([][]schemas.ChatMessage(nil), script.calls...)
	script.mu.Unlock()
	last := calls[len(calls)-1]
	foundAssistantCall := false
	for i, m := range last {
		if m.ChatAssistantMessage == nil || len(m.ToolCalls) == 0 {
			continue
		}
		foundAssistantCall = true
		for _, tc := range m.ToolCalls {
			if tc.ID == nil {
				t.Fatal("assistant tool call missing id")
			}
			matched := false
			for j := i + 1; j < len(last); j++ {
				if last[j].ChatToolMessage != nil && last[j].ToolCallID != nil && *last[j].ToolCallID == *tc.ID {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("assistant tool call %s has no tool message in replayed history: %+v", *tc.ID, last)
			}
		}
	}
	if !foundAssistantCall {
		t.Fatal("assistant tool call missing from replayed history")
	}
}

func TestApprovalsFastReply(t *testing.T) {
	a := NewApprovals()
	if a.Reply("missing", true) {
		t.Fatal("unknown id accepted")
	}
	id := a.Register("x")
	if id == "" || id == "x" {
		t.Fatalf("unexpected approval id %q", id)
	}
	if a.Reply("x", true) {
		t.Fatal("raw call id accepted")
	}
	if !a.Reply(id, true) {
		t.Fatal("reply not accepted")
	}
	if a.Reply(id, false) {
		t.Fatal("second reply accepted")
	}
	ok, err := a.Wait(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("fast reply lost: %v %v", ok, err)
	}
	if a.Reply(id, true) {
		t.Fatal("reply accepted after wait finished")
	}
}

func TestApprovalsWaitCancelCleansUp(t *testing.T) {
	a := NewApprovals()
	id := a.Register("x")
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		_, err := a.Wait(ctx, id)
		errs <- err
	}()
	cancel()
	select {
	case err := <-errs:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait did not return after cancel")
	}
	if a.Reply(id, true) {
		t.Fatal("cancelled entry still pending")
	}
	if len(a.pending) != 0 || len(a.replied) != 0 {
		t.Fatalf("maps not cleaned: pending=%d replied=%d", len(a.pending), len(a.replied))
	}
	for i := 0; i < 100; i++ {
		if a.Reply(fmt.Sprintf("missing-%d", i), true) {
			t.Fatal("unknown id accepted")
		}
	}
	if len(a.pending) != 0 || len(a.replied) != 0 {
		t.Fatalf("unknown replies grew maps: pending=%d replied=%d", len(a.pending), len(a.replied))
	}
	idY := a.Register("y")
	if !a.Reply(idY, true) {
		t.Fatal("reply not accepted")
	}
	ok, err := a.Wait(context.Background(), idY)
	if err != nil || !ok {
		t.Fatalf("wait: %v %v", ok, err)
	}
	if len(a.pending) != 0 || len(a.replied) != 0 {
		t.Fatalf("completed entry not cleaned: pending=%d replied=%d", len(a.pending), len(a.replied))
	}
}

func TestApprovalsConcurrent(t *testing.T) {
	a := NewApprovals()
	a1 := a.Register("call_0")
	b2 := a.Register("call_0")
	if a1 == "" || b2 == "" || a1 == b2 {
		t.Fatalf("approval ids not unique: %q %q", a1, b2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type result struct {
		approve bool
		err     error
	}
	ra := make(chan result, 1)
	rb := make(chan result, 1)
	go func() {
		ok, err := a.Wait(ctx, a1)
		ra <- result{ok, err}
	}()
	go func() {
		ok, err := a.Wait(ctx, b2)
		rb <- result{ok, err}
	}()
	if !a.Reply(b2, false) {
		t.Fatal("reply b2 not accepted")
	}
	if !a.Reply(a1, true) {
		t.Fatal("reply a1 not accepted")
	}
	if a.Reply(b2, true) || a.Reply(a1, false) || a.Reply("other", true) || a.Reply("call_0", true) {
		t.Fatal("extra reply accepted")
	}
	gotA := <-ra
	gotB := <-rb
	if gotA.err != nil || !gotA.approve {
		t.Fatalf("a1: %+v", gotA)
	}
	if gotB.err != nil || gotB.approve {
		t.Fatalf("b2: %+v", gotB)
	}
}

func TestApprovalDelayedReplyDoesNotResolveLaterCall(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("call_0", "memory_append", `{"text":"first"}`),
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "one")
	reqOne := waitEvent(t, events, "approval_required")
	if !a.Approvals.Reply(reqOne.ToolCallID, true) {
		t.Fatal("first reply not accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	script.mu.Lock()
	script.turns = []llm.Turn{
		toolTurn("call_0", "memory_append", `{"text":"second"}`),
		{Text: "done"},
	}
	script.mu.Unlock()
	events, errs = startRun(ctx, a, "two")
	reqTwo := waitEvent(t, events, "approval_required")
	if reqTwo.ToolCallID == reqOne.ToolCallID {
		t.Fatalf("reused approval id %q", reqTwo.ToolCallID)
	}
	if a.Approvals.Reply(reqOne.ToolCallID, true) {
		t.Fatal("delayed reply resolved a later approval")
	}
	if !a.Approvals.Reply(reqTwo.ToolCallID, false) {
		t.Fatal("second reply not accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "first" {
		t.Fatalf("memory: %q %v", mem, err)
	}
}

type keyedLLM struct {
	mu    sync.Mutex
	turns map[string][]llm.Turn
}

func (k *keyedLLM) StreamTurn(_ context.Context, _, _ string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	key := ""
	for _, m := range msgs {
		if m.Role == schemas.ChatMessageRoleUser {
			key = unstamped(m)
			break
		}
	}
	k.mu.Lock()
	turns := k.turns[key]
	if len(turns) == 0 {
		k.mu.Unlock()
		return llm.Turn{}, errors.New("no scripted turn for " + key)
	}
	t := turns[0]
	k.turns[key] = turns[1:]
	k.mu.Unlock()
	if t.Text != "" {
		onDelta(t.Text)
	}
	return t, nil
}

func TestApprovalConcurrentDuplicateCallIDs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, id := range []string{"s1", "s2"} {
		if err := st.CreateSession(context.Background(), store.Session{ID: id, Title: id, Provider: "p", Model: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.NewHolder(&config.RuntimeConfig{})
	l := &keyedLLM{turns: map[string][]llm.Turn{
		"one": {
			toolTurn("call_0", "skill_save", `{"name":"one","description":"first","body":"body one"}`),
			{Text: "done"},
		},
		"two": {
			toolTurn("call_0", "skill_save", `{"name":"two","description":"second","body":"body two"}`),
			{Text: "done"},
		},
	}}
	a := &Agent{
		Store: st, LLM: l, Workspace: &fakeWorkspace{files: map[string]string{}}, Config: cfg,
		Brain: &Brain{Dir: t.TempDir()}, Approvals: NewApprovals(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	eventsOne, errsOne := startRunOn(ctx, a, "s1", "one")
	eventsTwo, errsTwo := startRunOn(ctx, a, "s2", "two")
	reqOne := waitEvent(t, eventsOne, "approval_required")
	reqTwo := waitEvent(t, eventsTwo, "approval_required")
	if reqOne.Name != "skill_save" || reqTwo.Name != "skill_save" {
		t.Fatalf("events: %+v %+v", reqOne, reqTwo)
	}
	if reqOne.ToolCallID == "" || reqTwo.ToolCallID == "" || reqOne.ToolCallID == reqTwo.ToolCallID {
		t.Fatalf("approval ids not unique: %q %q", reqOne.ToolCallID, reqTwo.ToolCallID)
	}
	if !a.Approvals.Reply(reqOne.ToolCallID, true) {
		t.Fatal("reply one not accepted")
	}
	if !a.Approvals.Reply(reqTwo.ToolCallID, false) {
		t.Fatal("reply two not accepted")
	}
	if err := waitErr(t, errsOne); err != nil {
		t.Fatal(err)
	}
	if err := waitErr(t, errsTwo); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Brain.LoadSkill("one"); err != nil {
		t.Fatalf("approved skill not saved: %v", err)
	}
	if _, err := a.Brain.LoadSkill("two"); err == nil {
		t.Fatal("denied skill was saved")
	}
	oneTools := toolMessagesFor(t, a, "s1")
	twoTools := toolMessagesFor(t, a, "s2")
	if len(oneTools) != 1 || oneTools[0].ToolCallID != "call_0" || oneTools[0].Text != "saved skill one" {
		t.Fatalf("s1 tool messages: %+v", oneTools)
	}
	if len(twoTools) != 1 || twoTools[0].ToolCallID != "call_0" || twoTools[0].Text != "Denied by user" {
		t.Fatalf("s2 tool messages: %+v", twoTools)
	}
}

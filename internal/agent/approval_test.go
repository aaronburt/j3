package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func approvalAgent(t *testing.T, l LLM, rc *config.RuntimeConfig) (*Agent, *fakeWorkspace) {
	t.Helper()
	a, ws := setup(t, l)
	if rc == nil {
		rc = &config.RuntimeConfig{MaxSteps: 5}
	}
	if rc.MaxSteps == 0 {
		rc.MaxSteps = 5
	}
	a.Config = config.NewHolder(rc)
	a.Brain = &Brain{Dir: t.TempDir()}
	return a, ws
}

func startRun(ctx context.Context, a *Agent, prompt string) (<-chan Event, <-chan error) {
	events := make(chan Event, 64)
	errs := make(chan error, 1)
	go func() {
		errs <- a.Run(ctx, "s", prompt, func(e Event) { events <- e })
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
	t.Helper()
	msgs, err := a.Store.Messages(context.Background(), "s", 0)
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
	for _, name := range []string{"shell_exec", "file_read", "file_write", "file_patch", "file_search", "memory_read", "skill_load", "session_search", "web_search", "web_fetch"} {
		if got := rc.Policy(name); got != "auto" {
			t.Errorf("%s: got %q want auto", name, got)
		}
	}
	for _, name := range []string{"memory_append", "memory_replace", "skill_save", "mcp_tool", "mcp__server__tool", ""} {
		if got := rc.Policy(name); got != "ask" {
			t.Errorf("%s: got %q want ask", name, got)
		}
	}
	rc.Approvals = map[string]string{
		"memory_append": "auto",
		"shell_exec":    "deny",
		"file_read":     "ask",
		"skill_save":    "bogus",
	}
	cases := map[string]string{
		"memory_append":  "auto",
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
	if req.SessionID != "s" || req.ToolCallID != "c1" || req.Name != "memory_append" || req.Arguments != args || req.Text != full {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply("c1", true) {
		t.Fatal("reply not accepted")
	}
	if a.Approvals.Reply("c1", false) {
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
	if len(tools) != 1 || !strings.HasPrefix(tools[0].Text, "appended") {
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
	if req.Text != "do not save this" || req.ToolCallID != "c1" {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply("c1", false) {
		t.Fatal("deny reply not accepted")
	}
	if a.Approvals.Reply("c1", true) {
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
	if len(tools) != 1 || tools[0].Text != "Denied by user" {
		t.Fatalf("tool messages: %+v", tools)
	}
}

func TestApprovalDenyPolicy(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"echo hi"}`),
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "deny"}}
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
	if req.Name != "mcp_search" || req.ToolCallID != "c1" || req.Arguments != args || req.Text != args {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply("c1", false) {
		t.Fatal("deny reply not accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by user" {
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
	waitEvent(t, events, "approval_required")
	start := time.Now()
	cancel()
	err := waitErr(t, errs)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancel took %s", elapsed)
	}
	if a.Approvals.Reply("c1", true) {
		t.Fatal("cancelled approval is still pending")
	}
	mem, err := a.Brain.Memory()
	if err != nil || mem != "" {
		t.Fatalf("memory changed after cancel: %q %v", mem, err)
	}
	if tools := toolMessages(t, a); len(tools) != 0 {
		t.Fatalf("tool messages persisted after cancel: %+v", tools)
	}
}

func TestApprovalsFastReply(t *testing.T) {
	a := NewApprovals()
	if a.Reply("missing", true) {
		t.Fatal("unknown id accepted")
	}
	a.Register("x")
	if !a.Reply("x", true) {
		t.Fatal("reply not accepted")
	}
	if a.Reply("x", false) {
		t.Fatal("second reply accepted")
	}
	ok, err := a.Wait(context.Background(), "x")
	if err != nil || !ok {
		t.Fatalf("fast reply lost: %v %v", ok, err)
	}
	if a.Reply("x", true) {
		t.Fatal("reply accepted after wait finished")
	}
}

func TestApprovalsWaitCancelCleansUp(t *testing.T) {
	a := NewApprovals()
	a.Register("x")
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		_, err := a.Wait(ctx, "x")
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
	if a.Reply("x", true) {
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
	a.Register("y")
	if !a.Reply("y", true) {
		t.Fatal("reply not accepted")
	}
	ok, err := a.Wait(context.Background(), "y")
	if err != nil || !ok {
		t.Fatalf("wait: %v %v", ok, err)
	}
	if len(a.pending) != 0 || len(a.replied) != 0 {
		t.Fatalf("completed entry not cleaned: pending=%d replied=%d", len(a.pending), len(a.replied))
	}
}

func TestApprovalsConcurrent(t *testing.T) {
	a := NewApprovals()
	a.Register("a1")
	a.Register("b2")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type result struct {
		approve bool
		err     error
	}
	ra := make(chan result, 1)
	rb := make(chan result, 1)
	go func() {
		ok, err := a.Wait(ctx, "a1")
		ra <- result{ok, err}
	}()
	go func() {
		ok, err := a.Wait(ctx, "b2")
		rb <- result{ok, err}
	}()
	if !a.Reply("b2", false) {
		t.Fatal("reply b2 not accepted")
	}
	if !a.Reply("a1", true) {
		t.Fatal("reply a1 not accepted")
	}
	if a.Reply("b2", true) || a.Reply("a1", false) || a.Reply("other", true) {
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

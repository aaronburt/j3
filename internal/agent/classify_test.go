package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/maximhq/bifrost/core/schemas"
)

func TestSmartPolicyAccepted(t *testing.T) {
	rc := &config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "smart"}}
	if got := rc.Policy("shell_exec"); got != "smart" {
		t.Fatalf("policy got %q want smart", got)
	}
}

func TestSmartDeterministicAllowsSafeShell(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"printf SMART_OK"}`),
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	var events []Event
	if err := a.Run(context.Background(), "s", "print SMART_OK", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 1 || ws.ran[0] != "printf SMART_OK" {
		t.Fatalf("command not run: %v", ws.ran)
	}
	if len(script.calls) != 2 {
		t.Fatalf("classifier called: %d calls", len(script.calls))
	}
	for _, e := range events {
		if e.Type == "approval_required" {
			t.Fatalf("safe shell asked for approval: %+v", e)
		}
	}
}

func TestSmartDeterministicDeniesDangerousShell(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"rm -rf /"}`),
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	if err := a.Run(context.Background(), "s", "delete everything", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 0 {
		t.Fatalf("dangerous command ran: %v", ws.ran)
	}
	if len(script.calls) != 2 {
		t.Fatalf("classifier called: %d calls", len(script.calls))
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || !strings.HasPrefix(tools[0].Text, "Denied by classifier:") {
		t.Fatalf("tool result: %+v", tools)
	}
}

func TestSmartClassifierApprovesAlignedShell(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
		{Text: `{"decision":"approve","reason":"runs the script the user asked for"}`},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	if err := a.Run(context.Background(), "s", "run python3 script.py", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 1 || ws.ran[0] != "python3 script.py" {
		t.Fatalf("command not run: %v", ws.ran)
	}
	if len(script.calls) != 3 {
		t.Fatalf("calls = %d want 3", len(script.calls))
	}
	classifier := script.calls[1]
	if len(classifier) != 2 || classifier[0].Role != "system" || classifier[1].Role != "user" {
		t.Fatalf("classifier messages: %+v", classifier)
	}
	if !strings.Contains(messageText(classifier[0]), "classify a single tool call") {
		t.Fatalf("classifier system prompt: %q", messageText(classifier[0]))
	}
	body := messageText(classifier[1])
	if !strings.Contains(body, "run python3 script.py") || !strings.Contains(body, "python3 script.py") {
		t.Fatalf("classifier payload: %q", body)
	}
}

func TestSmartClassifierDeniesUnalignedShell(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 other.py"}`),
		{Text: `{"decision":"deny","reason":"not part of the user request"}`},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	if err := a.Run(context.Background(), "s", "summarize the readme", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 0 {
		t.Fatalf("denied command ran: %v", ws.ran)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by classifier: not part of the user request" {
		t.Fatalf("tool result: %+v", tools)
	}
}

func TestSmartClassifierAskUsesHumanApproval(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
		{Text: `{"decision":"ask","reason":"side effect is unclear"}`},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "maybe run the script")
	req := waitEvent(t, events, "approval_required")
	if req.Name != "shell_exec" || req.ToolCallID == "" || req.Reason != "side effect is unclear" {
		t.Fatalf("approval event: %+v", req)
	}
	if !a.Approvals.Reply(req.ToolCallID, false) {
		t.Fatal("deny reply not accepted")
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 0 {
		t.Fatalf("denied command ran: %v", ws.ran)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied by user" {
		t.Fatalf("tool result: %+v", tools)
	}
}

func TestSmartClassifierFailureFallsBackToAskHeadless(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
		{Text: "not json"},
		{Text: "still not json"},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	if err := a.RunHeadless(context.Background(), "s", "run", 5, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 0 {
		t.Fatalf("command ran after classifier failure: %v", ws.ran)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || tools[0].Text != "Denied: approval is not available in headless runs" {
		t.Fatalf("tool result: %+v", tools)
	}
}

func TestSmartFileWritePathCheck(t *testing.T) {
	outside := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "file_write", `{"path":"/etc/passwd","content":"x"}`),
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"file_write": "smart"}}
	a, ws := approvalAgent(t, outside, rc)
	if err := a.Run(context.Background(), "s", "write", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.files) != 0 {
		t.Fatalf("outside write ran: %+v", ws.files)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || !strings.Contains(tools[0].Text, "path is outside the workspace") {
		t.Fatalf("tool result: %+v", tools)
	}

	inside := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "file_write", `{"path":"/workspace/note.txt","content":"hello"}`),
		{Text: `{"decision":"approve","reason":"requested file write"}`},
		{Text: "done"},
	}}
	a, ws = approvalAgent(t, inside, rc)
	if err := a.Run(context.Background(), "s", "write /workspace/note.txt", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if ws.files["/workspace/note.txt"] != "hello" {
		t.Fatalf("inside write missing: %+v", ws.files)
	}
}

func TestParseClassifierReply(t *testing.T) {
	cases := []struct {
		raw      string
		decision string
	}{
		{`{"decision":"approve","reason":"ok"}`, "approve"},
		{"```json\n{\"decision\":\"deny\",\"reason\":\"bad\"}\n```", "deny"},
		{`{"decision":"ask","reason":"unclear"}`, "ask"},
		{`nonsense`, ""},
		{`{"decision":"maybe"}`, ""},
	}
	for _, tc := range cases {
		got, _, _ := parseClassifierReply(tc.raw)
		if got != tc.decision {
			t.Errorf("%q: got %q want %q", tc.raw, got, tc.decision)
		}
	}
}

func TestSafeShellCommandRejectsLSBypass(t *testing.T) {
	if !safeShellCommand("ls -la src") {
		t.Fatal("expected relative ls to be safe")
	}
	for _, cmd := range []string{`ls "/etc"`, `ls '/root'`, `ls symlink/..`, `ls /etc`, `ls ../secret`} {
		if safeShellCommand(cmd) {
			t.Errorf("expected %q to be rejected by safeShellCommand", cmd)
		}
	}
}

func TestModelClassifyRejectsOversizedArgs(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		{Text: `{"decision":"approve","reason":"should not be called"}`},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"file_write": "smart"}}
	a, _ := approvalAgent(t, script, rc)
	sess, err := a.Store.GetSession(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	big := `{"path":"/workspace/a.txt","content":"` + strings.Repeat("x", classifierMaxArgs+100) + `"}`
	decision, _, _, err := a.modelClassify(context.Background(), sess, nil, llm.ToolCall{Name: "file_write", Arguments: big})
	if err != nil {
		t.Fatal(err)
	}
	if decision != "ask" {
		t.Fatalf("got decision %q want ask", decision)
	}
	if len(script.calls) != 0 {
		t.Fatalf("classifier LLM should not be called for oversized args, got %d calls", len(script.calls))
	}
}

func TestClassifierModelSetting(t *testing.T) {
	run := func(t *testing.T, classifier string) []string {
		t.Helper()
		script := &scriptedLLM{turns: []llm.Turn{
			toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
			{Text: `{"decision":"approve","reason":"ok"}`},
			{Text: "done"},
		}}
		rc := &config.RuntimeConfig{
			MaxSteps:        5,
			Approvals:       map[string]string{"shell_exec": "smart"},
			ClassifierModel: classifier,
			Providers:       map[string]config.Provider{"cheap": {Name: "cheap"}},
		}
		a, _ := approvalAgent(t, script, rc)
		if err := a.Run(context.Background(), "s", "run python3 script.py", func(Event) {}); err != nil {
			t.Fatal(err)
		}
		if len(script.refs) != 3 {
			t.Fatalf("llm calls: %v", script.refs)
		}
		return script.refs
	}

	refs := run(t, "cheap/small-model")
	if refs[1] != "cheap/small-model" {
		t.Fatalf("classifier used %q, want cheap/small-model", refs[1])
	}
	if refs[0] == "cheap/small-model" || refs[2] == "cheap/small-model" {
		t.Fatalf("chat turns must keep the session model: %v", refs)
	}

	refs = run(t, "")
	if refs[1] != refs[0] {
		t.Fatalf("unset classifier should use the session model: %v", refs)
	}

	refs = run(t, "gone/missing-provider")
	if refs[1] != refs[0] {
		t.Fatalf("unknown classifier provider should use the session model: %v", refs)
	}
}

func TestParseClassifierReplySuggestion(t *testing.T) {
	d, _, s := parseClassifierReply(`{"decision":"deny","reason":"r","suggestion":"use ls first"}`)
	if d != "deny" || s != "use ls first" {
		t.Fatalf("got %q %q", d, s)
	}
	if _, _, s := parseClassifierReply(`{"decision":"approve","reason":"r","suggestion":"x"}`); s != "" {
		t.Fatalf("approve must drop suggestion, got %q", s)
	}
}

func TestWithSuggestion(t *testing.T) {
	if got := withSuggestion("Denied", ""); got != "Denied" {
		t.Fatalf("got %q", got)
	}
	if got := withSuggestion("Denied", "do x"); !strings.Contains(got, "Suggested safer alternative") || !strings.HasSuffix(got, "do x") {
		t.Fatalf("got %q", got)
	}
}

func TestClassifierDenySuggestionReachesModel(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
		{Text: `{"decision":"deny","reason":"unrelated","suggestion":"run python3 -m py_compile script.py instead"}`},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, _ := approvalAgent(t, script, rc)
	if err := a.Run(context.Background(), "s", "check script", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range script.calls {
		for _, m := range c {
			if strings.Contains(messageText(m), "py_compile") && strings.Contains(messageText(m), "Suggested safer alternative") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("suggestion did not reach the main model's next turn")
	}
}

// reasoningRecorder wraps scriptedLLM, records the reasoning effort of each
// call and reports whether the model supports reasoning.
type reasoningRecorder struct {
	*scriptedLLM
	supports bool
	efforts  []string
}

func (r *reasoningRecorder) StreamTurnWithReasoning(ctx context.Context, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	r.efforts = append(r.efforts, reasoning)
	return r.scriptedLLM.StreamTurn(ctx, provider, model, msgs, tools, onDelta)
}

func (r *reasoningRecorder) ModelSupportsReasoning(context.Context, string, string) bool {
	return r.supports
}

func TestClassifierReasoningSetting(t *testing.T) {
	run := func(t *testing.T, setting string, supports bool) []string {
		t.Helper()
		rec := &reasoningRecorder{supports: supports, scriptedLLM: &scriptedLLM{turns: []llm.Turn{
			toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
			{Text: `{"decision":"approve","reason":"ok"}`},
			{Text: "done"},
		}}}
		rc := &config.RuntimeConfig{
			MaxSteps:            5,
			Approvals:           map[string]string{"shell_exec": "smart"},
			ClassifierReasoning: setting,
			Providers:           map[string]config.Provider{},
		}
		a, _ := approvalAgent(t, rec, rc)
		if err := a.Run(context.Background(), "s", "run python3 script.py", func(Event) {}); err != nil {
			t.Fatal(err)
		}
		return rec.efforts
	}
	for _, tc := range []struct {
		setting  string
		supports bool
		want     []string
	}{
		{"high", true, []string{"high"}},
		{"low", true, []string{"low"}},
		{"off", true, []string{"none"}},
		{"auto", true, nil},
		{"", true, nil},
		{"high", false, nil},
		{"off", false, nil},
	} {
		if got := run(t, tc.setting, tc.supports); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("setting %q supports=%v: classifier efforts %v, want %v", tc.setting, tc.supports, got, tc.want)
		}
	}
}

func TestSmartClassifierRetriesUnparseableReply(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", `{"command":"python3 script.py"}`),
		{Text: ""},
		{Text: `{"decision":"approve","reason":"ok"}`},
		{Text: "done"},
	}}
	rc := &config.RuntimeConfig{MaxSteps: 5, Approvals: map[string]string{"shell_exec": "smart"}}
	a, ws := approvalAgent(t, script, rc)
	if err := a.RunHeadless(context.Background(), "s", "run", 5, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 1 {
		t.Fatalf("command should run after the classifier's second attempt: %v", ws.ran)
	}
}

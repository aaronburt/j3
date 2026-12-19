package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

func sshConfig(approval string) *config.RuntimeConfig {
	return &config.RuntimeConfig{MaxSteps: 5, SSHHosts: []config.SSHHost{
		{Name: "web1", Description: "Web server", Host: "10.0.0.5", User: "deploy", PrivateKey: "SECRET-KEY-MATERIAL", HostKey: "ssh-ed25519 AAAA", Approval: approval},
	}}
}

func TestSSHToolsHiddenWithoutHosts(t *testing.T) {
	a, _ := approvalAgent(t, &scriptedLLM{}, &config.RuntimeConfig{})
	for _, d := range a.ToolDefs() {
		if n := d.Function.Name; n == "ssh_exec" || n == "ssh_hosts" {
			t.Fatalf("%s offered with no trusted hosts", n)
		}
	}
	b, _ := approvalAgent(t, &scriptedLLM{}, sshConfig(""))
	found := 0
	for _, d := range b.ToolDefs() {
		if n := d.Function.Name; n == "ssh_exec" || n == "ssh_hosts" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected both ssh tools, got %d", found)
	}
}

func TestSSHHostsNeverLeaksCredentials(t *testing.T) {
	a, _ := approvalAgent(t, &scriptedLLM{}, sshConfig(""))
	out := a.RunTool(context.Background(), "ssh_hosts", "{}", "/workspace")
	if !strings.Contains(out, "web1") || strings.Contains(out, "SECRET") || strings.Contains(out, "10.0.0.5") || strings.Contains(out, "deploy") {
		t.Fatalf("unexpected ssh_hosts output: %q", out)
	}
}

func TestSSHExecPolicy(t *testing.T) {
	call := llm.ToolCall{Name: "ssh_exec", Arguments: `{"host":"web1","command":"uptime"}`}
	cases := []struct {
		name     string
		approval string
		tool     string
		want     string
	}{
		{"default is smart", "", "", "smart"},
		{"host ask", "ask", "", "ask"},
		{"host auto", "auto", "", "auto"},
		{"tool deny beats host auto", "auto", "deny", "deny"},
		{"tool ask applies", "", "ask", "ask"},
		{"tool auto still classified", "", "auto", "smart"},
	}
	for _, c := range cases {
		rc := sshConfig(c.approval)
		if c.tool != "" {
			rc.Approvals = map[string]string{"ssh_exec": c.tool}
		}
		a, _ := approvalAgent(t, &scriptedLLM{}, rc)
		if got := a.sshExecPolicy(call); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	a, _ := approvalAgent(t, &scriptedLLM{}, sshConfig("auto"))
	if got := a.sshExecPolicy(llm.ToolCall{Name: "ssh_exec", Arguments: `{"host":"nope","command":"id"}`}); got != "deny" {
		t.Errorf("unknown host: got %q want deny", got)
	}
}

func TestSSHExecClassifierAskPromptsUser(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "ssh_exec", `{"host":"web1","command":"systemctl restart nginx"}`),
		{Text: `{"decision":"ask","reason":"restarts a service the user did not mention"}`},
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, sshConfig(""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, errs := startRun(ctx, a, "check how long web1 has been up")
	req := waitEvent(t, events, "approval_required")
	if req.Name != "ssh_exec" || req.Text != "web1$ systemctl restart nginx" || req.Reason == "" {
		t.Fatalf("unexpected approval request: %+v", req)
	}
	a.Approvals.Reply(req.ToolCallID, false)
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	cm := messageText(script.calls[1][0])
	if !strings.Contains(cm, "ssh_exec") || !strings.Contains(cm, "real remote host") {
		t.Fatalf("classifier prompt lacks ssh guidance: %q", cm)
	}
}

func TestSSHExecClassifierDeny(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "ssh_exec", `{"host":"web1","command":"cat /etc/shadow"}`),
		{Text: `{"decision":"deny","reason":"unrelated to the request"}`},
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, sshConfig(""))
	if err := a.Run(context.Background(), "s", "check uptime on web1", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	tools := toolMessages(t, a)
	if len(tools) != 1 || !strings.HasPrefix(tools[0].Text, "Denied by classifier:") {
		t.Fatalf("tool result: %+v", tools)
	}
}

func TestSSHExecDeterministicDenials(t *testing.T) {
	for _, args := range []string{
		`{"host":"unknown","command":"uptime"}`,
		`{"host":"web1","command":"sudo reboot"}`,
		`{"host":"web1","command":""}`,
	} {
		script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "ssh_exec", args), {Text: "done"}}}
		a, _ := approvalAgent(t, script, sshConfig(""))
		if err := a.Run(context.Background(), "s", "do it", func(Event) {}); err != nil {
			t.Fatal(err)
		}
		if len(script.calls) != 2 {
			t.Fatalf("%s: classifier should not run, calls=%d", args, len(script.calls))
		}
		tools := toolMessages(t, a)
		if len(tools) != 1 || !strings.HasPrefix(tools[0].Text, "Denied") {
			t.Fatalf("%s: tool result %+v", args, tools)
		}
	}
}

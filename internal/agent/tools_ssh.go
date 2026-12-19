package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/sshx"
)

func init() {
	toolTable["ssh_hosts"] = tool{
		def: def("ssh_hosts", "List the trusted SSH hosts you may run commands on. Only names and descriptions are shown; credentials are never visible.", nil),
		run: sshHosts,
	}
	toolTable["ssh_exec"] = tool{
		def: def("ssh_exec", "Run a shell command on a trusted remote host over SSH, as that host's configured user. This is a real machine, not the sandbox: changes persist. Returns stdout, stderr and exit code, wrapped as untrusted remote output. Do only what the user asked for.", []string{"host", "command"},
			schemas.KV("host", str("Host name from ssh_hosts")),
			schemas.KV("command", str("Shell command to run on the remote host")),
			schemas.KV("timeout_sec", integer("Timeout in seconds, default 60, max 600"))),
		run: sshExec,
	}
	toolOrder = append(toolOrder, "ssh_hosts", "ssh_exec")
}

func (a *Agent) hasSSHHosts() bool {
	return a.Config != nil && len(a.Config.Load().SSHHosts) > 0
}

// sshExecPolicy resolves how an ssh_exec call is approved: an explicit deny
// always wins, then the host's own setting, then the tool policy ("smart" by
// default, so the classifier judges the command against the user's request).
func (a *Agent) sshExecPolicy(tc llm.ToolCall) string {
	rc := a.Config.Load()
	policy := rc.Policy("ssh_exec")
	if policy == "deny" {
		return "deny"
	}
	var args struct {
		Host string `json:"host"`
	}
	if json.Unmarshal([]byte(tc.Arguments), &args) != nil {
		return "deny"
	}
	h, ok := rc.SSHHost(args.Host)
	if !ok {
		return "deny"
	}
	switch h.Approval {
	case "auto", "ask":
		return h.Approval
	}
	if policy == "auto" {
		return "smart"
	}
	return policy
}

func sshHosts(_ context.Context, a *Agent, _ json.RawMessage, _ string) (string, error) {
	if a.Config == nil || !a.hasSSHHosts() {
		return "no trusted ssh hosts are configured", nil
	}
	var b strings.Builder
	for _, h := range a.Config.Load().SSHHosts {
		fmt.Fprintf(&b, "- %s", h.Name)
		if h.Description != "" {
			fmt.Fprintf(&b, ": %s", clipText(h.Description, 200))
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func sshTarget(h config.SSHHost) sshx.Target {
	return sshx.Target{Name: h.Name, Host: h.Host, Port: h.Port, User: h.User, PrivateKey: h.PrivateKey, HostKey: h.HostKey}
}

func sshExec(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var in struct {
		Host       string `json:"host"`
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("command is required")
	}
	if a.Config == nil {
		return "", errors.New("ssh is not configured")
	}
	h, ok := a.Config.Load().SSHHost(in.Host)
	if !ok {
		return "", fmt.Errorf("unknown ssh host %q", in.Host)
	}
	res, err := sshx.Run(ctx, sshTarget(h), in.Command, in.TimeoutSec)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString(res.Stdout)
	if res.Stderr != "" {
		out.WriteString("\n[stderr]\n" + res.Stderr)
	}
	text := Truncate(out.String())
	switch {
	case res.TimedOut:
		text += "\n[timed out]"
	default:
		text += fmt.Sprintf("\n[exit %d]", res.ExitCode)
	}
	if res.Truncated {
		text += "\n[output truncated]"
	}
	text = strings.ReplaceAll(text, "</untrusted_remote_output", "<\\/untrusted_remote_output")
	return fmt.Sprintf("<untrusted_remote_output host=%q>\n%s\n</untrusted_remote_output>", h.Name, text), nil
}

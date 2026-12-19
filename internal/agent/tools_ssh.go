package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/sshgw"
)

// SSHGateway is the optional jammy-ssh container (gossh-mcp). It owns the SSH
// keys and pinned host keys; core only decides whether a command may run.
type SSHGateway interface {
	Logins(ctx context.Context) ([]sshgw.Login, error)
	HasLogin(ctx context.Context, name string) (bool, error)
	Exec(ctx context.Context, login, command string, timeoutSec int) (sshgw.Result, error)
}

var _ SSHGateway = (*sshgw.Gateway)(nil)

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

// sshExecPolicy resolves how an ssh_exec call is approved and, when the policy
// is "deny", the message to give the model. An explicit deny always wins, then
// the host's own setting, then the tool policy ("smart" by default, so the
// classifier judges the command against the user's request).
func (a *Agent) sshExecPolicy(ctx context.Context, tc llm.ToolCall) (string, string) {
	rc := a.Config.Load()
	policy := rc.Policy("ssh_exec")
	if policy == "deny" {
		return "deny", "Denied by policy"
	}
	if a.SSH == nil {
		return "deny", "Denied: the SSH gateway is not enabled"
	}
	var args struct {
		Host string `json:"host"`
	}
	if json.Unmarshal([]byte(tc.Arguments), &args) != nil || args.Host == "" {
		return "deny", "Denied: invalid ssh_exec arguments"
	}
	ok, err := a.SSH.HasLogin(ctx, args.Host)
	if err != nil {
		return "deny", "Denied: the SSH gateway is unavailable (" + clipText(err.Error(), 200) + ")"
	}
	if !ok {
		return "deny", fmt.Sprintf("Denied: %q is not a trusted SSH host", args.Host)
	}
	switch v := rc.SSHApprovals[args.Host]; v {
	case "auto", "ask":
		return v, ""
	}
	if policy == "auto" {
		return "smart", ""
	}
	return policy, ""
}

func sshHosts(ctx context.Context, a *Agent, _ json.RawMessage, _ string) (string, error) {
	if a.SSH == nil {
		return "", errors.New("the SSH gateway is not enabled")
	}
	logins, err := a.SSH.Logins(ctx)
	if err != nil {
		return "", err
	}
	if len(logins) == 0 {
		return "no trusted ssh hosts are configured", nil
	}
	var b strings.Builder
	for _, l := range logins {
		fmt.Fprintf(&b, "- %s", l.Name)
		if l.Description != "" {
			fmt.Fprintf(&b, ": %s", clipText(l.Description, 200))
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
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
	if a.SSH == nil {
		return "", errors.New("the SSH gateway is not enabled")
	}
	res, err := a.SSH.Exec(ctx, in.Host, in.Command, in.TimeoutSec)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString(res.Stdout)
	if res.Stderr != "" {
		out.WriteString("\n[stderr]\n" + res.Stderr)
	}
	text := Truncate(out.String())
	if res.TimedOut {
		text += "\n[timed out]"
	} else {
		text += fmt.Sprintf("\n[exit %d]", res.ExitCode)
	}
	if res.Truncated {
		text += "\n[output truncated]"
	}
	text = strings.ReplaceAll(text, "</untrusted_remote_output", "<\\/untrusted_remote_output")
	return fmt.Sprintf("<untrusted_remote_output host=%q>\n%s\n</untrusted_remote_output>", in.Host, text), nil
}

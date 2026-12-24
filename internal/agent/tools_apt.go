package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/execclient"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
)

// PackageInstaller is a workspace whose execd can install packages as root.
type PackageInstaller interface {
	AptInstall(ctx context.Context, req ipc.AptInstallRequest, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error)
}

var _ PackageInstaller = (*execclient.Client)(nil)

const maxInstallReason = 300

type aptArgs struct {
	Packages []string `json:"packages"`
	Reason   string   `json:"reason"`
}

func init() {
	toolTable["apt_install"] = tool{
		def: def("apt_install", "Install Ubuntu packages in the sandbox. Commands there run without root, so this is the only way to add a system package. The user is asked to approve every call, so name everything the task needs in one call. Use pip, npm or cargo through shell_exec for language libraries, which need no root.", []string{"packages", "reason"},
			schemas.KV("packages", map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Exact apt package names, with no options or versions"}),
			schemas.KV("reason", str("Why the task needs them, in one short sentence the user will read"))),
		run: aptInstall,
	}
	toolOrder = append(toolOrder, "apt_install")
}

func parseAptArgs(raw []byte) (aptArgs, error) {
	var in aptArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, errors.New("invalid apt_install arguments")
	}
	if err := ipc.ValidPackages(in.Packages); err != nil {
		return in, err
	}
	// One line, so it cannot pass itself off as part of the card.
	in.Reason = clipText(strings.Join(strings.Fields(in.Reason), " "), maxInstallReason)
	if in.Reason == "" {
		return in, errors.New("reason is required")
	}
	return in, nil
}

// aptApproval asks the user about every install. Unlike other tools, no
// setting, classifier or earlier approval can let one through; "deny" still
// refuses them all.
func (a *Agent) aptApproval(ctx context.Context, headless bool, sessionID string, tc llm.ToolCall, emit func(Event)) (string, bool, error) {
	if a.Config.Load().Policy("apt_install") == "deny" {
		return "Denied by policy", false, nil
	}
	if _, err := parseAptArgs([]byte(tc.Arguments)); err != nil {
		return "Denied: " + err.Error(), false, nil
	}
	if headless {
		return "Denied: approval is not available in headless runs", false, nil
	}
	return a.askApproval(ctx, sessionID, tc, "", "", emit)
}

func aptInstall(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	in, err := parseAptArgs(raw)
	if err != nil {
		return "", err
	}
	installer, ok := a.Workspace.(PackageInstaller)
	if !ok {
		return "", errors.New("the workspace cannot install packages")
	}
	var out strings.Builder
	final, err := installer.AptInstall(ctx, ipc.AptInstallRequest{Packages: in.Packages}, func(c ipc.ExecChunk) {
		out.WriteString(c.Data)
	})
	if err != nil {
		return "", err
	}
	if final.Stream == ipc.StreamError {
		return Truncate(out.String()) + "\nerror: " + final.Data, nil
	}
	code := 0
	if final.ExitCode != nil {
		code = *final.ExitCode
	}
	return Truncate(out.String()) + fmt.Sprintf("\n[exit %d]", code), nil
}

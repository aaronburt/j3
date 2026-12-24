package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
)

type aptWorkspace struct {
	fakeWorkspace
	installs [][]string
}

func (w *aptWorkspace) AptInstall(_ context.Context, req ipc.AptInstallRequest, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	w.installs = append(w.installs, req.Packages)
	onChunk(ipc.ExecChunk{Stream: ipc.StreamStdout, Data: "Setting up jq"})
	code := 0
	return ipc.ExecChunk{Stream: ipc.StreamExit, ExitCode: &code}, nil
}

const aptCall = `{"packages":["jq","ffmpeg"],"reason":"to convert\nthe video"}`

func aptAgent(t *testing.T, script *scriptedLLM, rc *config.RuntimeConfig) (*Agent, *aptWorkspace) {
	t.Helper()
	a, _ := approvalAgent(t, script, rc)
	w := &aptWorkspace{}
	a.Workspace = w
	return a, w
}

func TestAptInstallAlwaysAsks(t *testing.T) {
	for _, policy := range []string{"", "auto", "smart", "ask"} {
		for _, approve := range []bool{true, false} {
			rc := &config.RuntimeConfig{}
			if policy != "" {
				rc.Approvals = map[string]string{"apt_install": policy}
			}
			script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "apt_install", aptCall), {Text: "done"}}}
			a, w := aptAgent(t, script, rc)
			ctx, cancel := context.WithCancel(context.Background())
			events, errs := startRun(ctx, a, "convert my video")
			req := waitEvent(t, events, "approval_required")
			if req.Text != "jq ffmpeg\n\nWhy: to convert the video" || len(w.installs) != 0 {
				t.Fatalf("%q: card %q, installs before approval %v", policy, req.Text, w.installs)
			}
			a.Approvals.Reply(req.ToolCallID, approve)
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
			cancel()
			if approve != (len(w.installs) == 1) {
				t.Fatalf("%q approve=%v: installs %v", policy, approve, w.installs)
			}
		}
	}
}

func TestAptInstallDeniedWithoutAsking(t *testing.T) {
	cases := []struct {
		name, args, policy, want string
		headless                 bool
	}{
		{name: "headless", args: aptCall, headless: true, want: "headless"},
		{name: "policy deny", args: aptCall, policy: "deny", want: "Denied by policy"},
		{name: "option", args: `{"packages":["-oAPT::Foo=1"],"reason":"x"}`, want: "not a package name"},
		{name: "removal", args: `{"packages":["bash-"],"reason":"x"}`, want: "not a package name"},
		{name: "path", args: `{"packages":["./evil.deb"],"reason":"x"}`, want: "not a package name"},
		{name: "no reason", args: `{"packages":["jq"],"reason":" "}`, want: "reason is required"},
	}
	for _, c := range cases {
		rc := &config.RuntimeConfig{}
		if c.policy != "" {
			rc.Approvals = map[string]string{"apt_install": c.policy}
		}
		script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "apt_install", c.args), {Text: "done"}}}
		a, w := aptAgent(t, script, rc)
		run := a.Run
		if c.headless {
			run = func(ctx context.Context, id, prompt string, emit func(Event)) error {
				return a.RunHeadless(ctx, id, prompt, 5, emit)
			}
		}
		err := run(context.Background(), "s", "go", func(e Event) {
			if e.Type == "approval_required" {
				t.Errorf("%s: asked the user", c.name)
				a.Approvals.Reply(e.ToolCallID, false)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		tools := toolMessages(t, a)
		if len(tools) != 1 || !strings.Contains(tools[0].Text, c.want) || len(w.installs) != 0 {
			t.Errorf("%s: %+v installs %v", c.name, tools, w.installs)
		}
	}
}

package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

func TestWorkspaceScript(t *testing.T) {
	for command, want := range map[string]bool{
		"python3 weather.py London":   true,
		"bash apps/refresh.sh":        true,
		"python3 -c x":                false,
		"python3":                     false,
		"python3 a.py; rm -r x":       false,
		"python3 a.py $(cat secrets)": false,
		"node a.js":                   false,
		"./a.sh":                      false,
	} {
		if _, ok := workspaceScript(command); ok != want {
			t.Errorf("%q: %v, want %v", command, ok, want)
		}
	}
}

// Always allow lasts exactly as long as the script is unedited.
func TestAlwaysAllowShellScript(t *testing.T) {
	const args = `{"command":"python3 w.py"}`
	llmScript := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "shell_exec", args), {Text: "done"},
		toolTurn("c2", "shell_exec", args), {Text: "done"},
		toolTurn("c3", "shell_exec", args), {Text: "done"},
	}}
	a, ws := approvalAgent(t, llmScript, &config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "ask"}})
	ws.files["/workspace/w.py"] = "print(1)"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, errs := startRun(ctx, a, "run it")
	req := waitEvent(t, events, "approval_required")
	if !req.CanAlways || !a.Approvals.ReplyAlways(req.ToolCallID) {
		t.Fatalf("approval event: %+v", req)
	}
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}

	events, errs = startRun(ctx, a, "again")
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	for len(events) > 0 {
		if e := <-events; e.Type == "approval_required" {
			t.Fatal("asked again for an unedited script")
		}
	}
	if len(ws.ran) != 2 {
		t.Fatal(ws.ran)
	}

	ws.files["/workspace/w.py"] = "print(2)"
	events, errs = startRun(ctx, a, "once more")
	req = waitEvent(t, events, "approval_required")
	a.Approvals.Reply(req.ToolCallID, false)
	if err := waitErr(t, errs); err != nil {
		t.Fatal(err)
	}
	if len(ws.ran) != 2 {
		t.Fatal("the edited script ran", ws.ran)
	}
}

func TestAppRefreshScript(t *testing.T) {
	ctx := context.Background()
	a, ws := approvalAgent(t, &scriptedLLM{}, &config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "ask"}})
	a.Scheduler = &fakeScheduler{}
	call := func(name, args string) string {
		return a.RunTool(withSession(ctx, "s"), name, args, "")
	}
	ws.files["/workspace/w.html"] = "<p>old</p>"
	ws.files["/workspace/w.py"] = "print('<p>new</p>')"
	if out := call("app_save", `{"name":"Weather","path":"/workspace/w.html","script":"/workspace/w.py"}`); !strings.HasPrefix(out, "pinned app ") {
		t.Fatal(out)
	}
	apps, err := a.Store.ListApps(ctx)
	if err != nil || len(apps) != 1 {
		t.Fatal(apps, err)
	}
	id := apps[0].ID
	call("schedule_create", `{"name":"n","schedule":"0 7 * * *","prompt":"the weather","app_id":"`+id+`"}`)
	jobs, err := a.Store.ListCrons(ctx)
	if err != nil || len(jobs) != 1 || !strings.Contains(jobs[0].Prompt, "app_update") {
		t.Fatal(jobs, err)
	}

	// Not allowed yet, so the run goes to the model, which can ask.
	if a.RefreshByScript(ctx, jobs[0].ID) || len(ws.ran) != 0 {
		t.Fatal("ran without being allowed", ws.ran)
	}
	run, ok := a.scriptRunOf(ctx, "", llm.ToolCall{Name: "app_update", Arguments: `{"id":"` + id + `"}`})
	if !ok {
		t.Fatal("no script run")
	}
	if err := a.Store.AllowScript(ctx, run.hash, run.label); err != nil {
		t.Fatal(err)
	}
	ws.out = "<p>new</p>"
	if !a.RefreshByScript(ctx, jobs[0].ID) {
		t.Fatal("an allowed script did not run")
	}
	app, err := a.Store.GetApp(ctx, id)
	if err != nil || app.HTML != "<p>new</p>" {
		t.Fatal(app.HTML, err)
	}
	if len(ws.argv) != 5 || ws.argv[1] != "-I" || ws.argv[3] != "print('<p>new</p>')" {
		t.Fatal(ws.argv)
	}

	// Editing the script ends the permission.
	ws.files["/workspace/w.py"] = "print('<p>other</p>')"
	if out := call("app_save", `{"name":"Weather","path":"/workspace/w.html","script":"/workspace/w.py"}`); !strings.HasPrefix(out, "updated app ") {
		t.Fatal(out)
	}
	before := len(ws.ran)
	if a.RefreshByScript(ctx, jobs[0].ID) || len(ws.ran) != before {
		t.Fatal("an edited script ran")
	}

	list, err := a.Store.AllowedScripts(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if err := a.Store.RemoveAllowedScript(ctx, list[0].Hash); err != nil {
		t.Fatal(err)
	}
	if list, err = a.Store.AllowedScripts(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

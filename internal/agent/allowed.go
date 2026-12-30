package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"path"
	"slices"
	"strings"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

// maxAllowedScriptBytes caps a workspace script that can be always allowed.
const maxAllowedScriptBytes = 256 << 10

// scriptRun is a call the user can choose to always allow: hash covers
// everything that names what runs, and label says what it is.
type scriptRun struct {
	hash, label, preview string
}

func hashScript(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		sum := sha256.Sum256([]byte(p))
		h.Write(sum[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// workspaceScript reports whether command runs a script file and nothing else,
// such as "python3 weather.py London", and returns its words.
func workspaceScript(command string) ([]string, bool) {
	if !simpleChars.MatchString(command) {
		return nil, false
	}
	argv := strings.Fields(command)
	if len(argv) < 2 || strings.HasPrefix(argv[1], "-") {
		return nil, false
	}
	switch argv[0] {
	case "python3", "bash", "sh":
		return argv, true
	}
	return nil, false
}

// shellScriptRun identifies a script command by the words, the folder and the
// script's current contents. Files the script loads are not covered.
func (a *Agent) shellScriptRun(ctx context.Context, command, cwd string) (scriptRun, []string, bool) {
	argv, ok := workspaceScript(command)
	if !ok || a.Workspace == nil {
		return scriptRun{}, nil, false
	}
	if cwd == "" {
		cwd = "/workspace"
	}
	file := argv[1]
	if !path.IsAbs(file) {
		file = path.Join(cwd, file)
	}
	data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: file, MaxBytes: maxAllowedScriptBytes})
	if err != nil || len(data) > maxAllowedScriptBytes {
		return scriptRun{}, nil, false
	}
	words := strings.Join(argv, " ")
	return scriptRun{hash: hashScript("shell", words, cwd, string(data)), label: words, preview: command}, argv, true
}

// scriptRunOf identifies the script a call would run, when it runs one.
func (a *Agent) scriptRunOf(ctx context.Context, cwd string, tc llm.ToolCall) (scriptRun, bool) {
	var args struct {
		ID      string `json:"id"`
		Command string `json:"command"`
	}
	if a.Store == nil || json.Unmarshal([]byte(tc.Arguments), &args) != nil {
		return scriptRun{}, false
	}
	switch tc.Name {
	case "shell_exec":
		run, _, ok := a.shellScriptRun(ctx, args.Command, cwd)
		return run, ok
	case "app_update":
		app, err := a.app(ctx, args.ID)
		if err != nil || app.RefreshScript == "" {
			return scriptRun{}, false
		}
		return scriptRun{
			hash:    hashScript("app", app.ID, app.RefreshScript),
			label:   "Refresh of app " + app.Name,
			preview: "Refresh " + app.Name + " with this script:\n\n" + app.RefreshScript,
		}, true
	}
	return scriptRun{}, false
}

// RefreshByScript does the work of an app's refresh job without a model, when
// the job's app has a script that may run unattended. It reports false when a
// model is needed: there is no script, running it needs the user's approval or
// the script failed, so that the model can ask or repair it.
func (a *Agent) RefreshByScript(ctx context.Context, cronID string) bool {
	if a.Store == nil || a.Workspace == nil || cronID == "" {
		return false
	}
	apps, err := a.Store.ListApps(ctx)
	if err != nil {
		log.Printf("scheduled refresh: %v", err)
		return false
	}
	i := slices.IndexFunc(apps, func(app store.App) bool { return app.CronID == cronID })
	if i < 0 {
		return false
	}
	raw, err := json.Marshal(map[string]string{"id": apps[i].ID})
	if err != nil {
		return false
	}
	call := llm.ToolCall{Name: "app_update", Arguments: string(raw)}
	run, ok := a.scriptRunOf(ctx, "", call)
	if !ok {
		return false
	}
	switch a.scriptPolicy(call.Name) {
	case "auto":
	case "ask", "smart":
		if allowed, err := a.Store.IsScriptAllowed(ctx, run.hash); err != nil || !allowed {
			return false
		}
	default:
		return false
	}
	if _, err := appUpdate(ctx, a, raw, ""); err != nil {
		log.Printf("scheduled refresh of app %s: %v", apps[i].ID, err)
		return false
	}
	return true
}

// scriptPolicy is the approval setting for app_update. A refresh script is a
// command in the sandbox, so unless set itself it follows shell_exec.
func (a *Agent) scriptPolicy(tool string) string {
	rc := a.Config.Load()
	if policy, ok := rc.ExplicitPolicy(tool); ok {
		return policy
	}
	return rc.Policy("shell_exec")
}

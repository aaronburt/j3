package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

const (
	maxSubagentTasks    = 4
	defaultSubagentStep = 15
	maxSubagentSteps    = 40
	maxSubagentTaskLen  = 8 << 10
	subagentTimeout     = 15 * time.Minute
	subagentTitlePrefix = "[subagent] "
)

type subagentKey struct{}

func withSubagent(ctx context.Context) context.Context {
	return context.WithValue(ctx, subagentKey{}, true)
}

func inSubagent(ctx context.Context) bool {
	v, _ := ctx.Value(subagentKey{}).(bool)
	return v
}

var subagentResultClose = regexp.MustCompile(`(?i)</\s*untrusted_subagent_result\b[^>]*>`)

// wrapSubagentResults marks each report as untrusted: a subagent can repeat
// what it read. The reports share the tool output budget, so truncation never
// cuts off a closing tag.
func wrapSubagentResults(secs map[string]config.Secret, reports []string) string {
	var b strings.Builder
	for i, r := range reports {
		r = truncateEnds(redactSecrets(secs, r), headBytes/len(reports), tailBytes/len(reports))
		r = subagentResultClose.ReplaceAllString(r, `<\/untrusted_subagent_result>`)
		fmt.Fprintf(&b, "<untrusted_subagent_result n=\"%d\">\n%s\n</untrusted_subagent_result>\n", i+1, r)
	}
	return strings.TrimRight(b.String(), "\n")
}

// delegation is what a subagent's tool calls are judged against. Its own
// history starts with a task the assistant wrote, which must not count as a
// request from the user.
type delegation struct {
	requests []string
	cards    []string
	summary  string
	task     string
}

type delegationKey struct{}

func delegationFrom(ctx context.Context) (delegation, bool) {
	d, ok := ctx.Value(delegationKey{}).(delegation)
	return d, ok
}

// The tool is registered from init because its run function re-enters the
// agent loop, which reads toolTable (a static initializer would be a cycle).
func init() {
	toolTable["subagent_run"] = tool{
		def: def("subagent_run",
			"Delegate self-contained subtasks to subagents that run in parallel, each in its own fresh session with the same workspace and tools but no memory writes, web_fetch approvals or further delegation. Each subagent sees only its task text, so include every path, fact and constraint it needs and say what to report back. Returns each subagent's final report. Use for independent pieces of a large task; do small steps yourself.",
			[]string{"tasks"},
			schemas.KV("tasks", map[string]any{
				"type":        "array",
				"description": fmt.Sprintf("1 to %d self-contained task descriptions", maxSubagentTasks),
				"items":       map[string]any{"type": "string"},
			}),
			schemas.KV("max_steps", integer(fmt.Sprintf("Step budget per subagent, default %d, max %d", defaultSubagentStep, maxSubagentSteps)))),
		run: subagentRun,
	}
	toolOrder = append(toolOrder, "subagent_run")
}

func newSubagentID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func subagentRun(ctx context.Context, a *Agent, raw json.RawMessage, cwd string) (string, error) {
	if inSubagent(ctx) {
		return "", errors.New("subagents cannot start subagents")
	}
	var in struct {
		Tasks    []string `json:"tasks"`
		MaxSteps int      `json:"max_steps"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	var tasks []string
	for _, t := range in.Tasks {
		if t = strings.TrimSpace(t); t != "" {
			tasks = append(tasks, t)
		}
	}
	if len(tasks) == 0 || len(tasks) > maxSubagentTasks {
		return "", fmt.Errorf("tasks must hold 1 to %d non-empty strings", maxSubagentTasks)
	}
	for _, t := range tasks {
		if len(t) > maxSubagentTaskLen {
			return "", fmt.Errorf("a task exceeds %d bytes", maxSubagentTaskLen)
		}
	}
	steps := in.MaxSteps
	if steps <= 0 {
		steps = defaultSubagentStep
	}
	steps = min(steps, maxSubagentSteps)

	parent, err := a.Store.GetSession(ctx, sessionIDFromContext(ctx))
	if err != nil {
		return "", err
	}
	history, err := a.load(ctx, parent)
	if err != nil {
		return "", err
	}
	from := delegation{
		requests: recentUserRequests(history.msgs),
		cards:    recentCardAnswers(history.msgs),
		summary:  parent.CompactionSummary,
	}
	results := make([]string, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		d := from
		d.task = task
		go func() {
			defer wg.Done()
			results[i] = a.runSubagent(context.WithValue(ctx, delegationKey{}, d), parent, cwd, task, steps)
		}()
	}
	wg.Wait()

	return wrapSubagentResults(a.secrets(), results), nil
}

func (a *Agent) runSubagent(ctx context.Context, parent store.Session, cwd, task string, steps int) string {
	id := newSubagentID()
	sess := store.Session{ID: id, Title: autoTitleSub(task), Provider: parent.Provider, Model: parent.Model, WorkingDir: cwd, ParentID: parent.ID}
	if err := a.Store.CreateSession(ctx, sess); err != nil {
		return "error: " + err.Error()
	}
	runCtx, cancel := context.WithTimeout(withSubagent(ctx), subagentTimeout)
	defer cancel()
	var (
		mu       sync.Mutex
		errText  string
		hitLimit bool
	)
	err := a.run(runCtx, runOptions{sessionID: id, prompt: task, maxSteps: steps, headless: true, subagent: true}, func(e Event) {
		switch e.Type {
		case "cost_update":
			emitMediaCost(ctx, e.TokensIn, e.TokensOut, e.CostUSD)
		case "error":
			mu.Lock()
			if errText == "" {
				errText = e.Text
			}
			hitLimit = strings.HasPrefix(e.Text, "stopped after")
			mu.Unlock()
		}
	})
	report := a.lastAssistantText(ctx, id)
	switch {
	case err != nil:
		return fmt.Sprintf("error: %v\n%s", err, report)
	case hitLimit:
		return "[stopped at its step limit; report may be incomplete]\n" + report
	case errText != "":
		return "error: " + errText + "\n" + report
	case report == "":
		return "[subagent produced no report]"
	}
	return report
}

func autoTitleSub(task string) string {
	if t := autoTitle(task); t != "" {
		return subagentTitlePrefix + t
	}
	return strings.TrimSpace(subagentTitlePrefix)
}

func (a *Agent) lastAssistantText(ctx context.Context, sessionID string) string {
	msgs, err := a.Store.Messages(context.WithoutCancel(ctx), sessionID, 0)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == string(schemas.ChatMessageRoleAssistant) && strings.TrimSpace(msgs[i].Text) != "" {
			return strings.TrimSpace(msgs[i].Text)
		}
	}
	return ""
}

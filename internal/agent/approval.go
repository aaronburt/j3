package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"

	"github.com/aaronburt/j3/internal/llm"
)

// decision is the user's answer. always also allows the same script next time,
// and is ignored for a call that runs no script.
type decision struct{ approve, always bool }

type Approvals struct {
	mu      sync.Mutex
	pending map[string]chan decision
	replied map[string]bool
}

func NewApprovals() *Approvals {
	return &Approvals{
		pending: map[string]chan decision{},
		replied: map[string]bool{},
	}
}

func (a *Approvals) Register(_ string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = map[string]chan decision{}
	}
	if a.replied == nil {
		a.replied = map[string]bool{}
	}
	for {
		id := "approval_" + rand.Text()
		if _, exists := a.pending[id]; exists {
			continue
		}
		a.pending[id] = make(chan decision, 1)
		return id
	}
}

func (a *Approvals) Wait(ctx context.Context, id string) (bool, error) {
	d, err := a.wait(ctx, id)
	return d.approve, err
}

func (a *Approvals) wait(ctx context.Context, id string) (decision, error) {
	a.mu.Lock()
	ch, ok := a.pending[id]
	a.mu.Unlock()
	if !ok {
		return decision{}, ctx.Err()
	}
	cleanup := func() {
		a.mu.Lock()
		if a.pending[id] == ch {
			delete(a.pending, id)
			delete(a.replied, id)
		}
		a.mu.Unlock()
	}
	defer cleanup()
	select {
	case d := <-ch:
		if err := ctx.Err(); err != nil {
			return decision{}, err
		}
		return d, nil
	case <-ctx.Done():
		return decision{}, ctx.Err()
	}
}

func (a *Approvals) Reply(id string, approve bool) bool {
	return a.reply(id, decision{approve: approve})
}

// ReplyAlways approves the call and keeps allowing its script while unedited.
func (a *Approvals) ReplyAlways(id string) bool {
	return a.reply(id, decision{approve: true, always: true})
}

func (a *Approvals) reply(id string, d decision) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.pending[id]
	if !ok || a.replied[id] {
		return false
	}
	if a.replied == nil {
		a.replied = map[string]bool{}
	}
	select {
	case ch <- d:
		a.replied[id] = true
		return true
	default:
		return false
	}
}

func approvalPreview(tc llm.ToolCall) string {
	switch tc.Name {
	case "schedule_create":
		var args scheduleArgs
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			when := args.Schedule
			if args.Once {
				when += " (once)"
			}
			if args.AppID != "" {
				when += "\nkeeps pinned app " + args.AppID + " updated"
			}
			return args.Name + "\n" + when + "\n\n" + args.Prompt
		}
	case "goal_create", "goal_update":
		if s, ok := goalPreview(tc.Arguments, "", ""); ok {
			return s
		}
	case "memory_append":
		var args struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			return args.Text
		}
	case "memory_replace":
		var args struct {
			OldText string `json:"old_text"`
			NewText string `json:"new_text"`
		}
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			return "- " + args.OldText + "\n+ " + args.NewText
		}
	case "skill_save":
		var args struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Body        string `json:"body"`
		}
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			return args.Name + "\n" + args.Description + "\n\n" + args.Body
		}
	case "web_fetch", "browser_open":
		if u, ok := fetchURLArg(tc.Arguments); ok {
			return u
		}
	case "http_request":
		var args struct {
			Method string `json:"method"`
			URL    string `json:"url"`
			Body   string `json:"body"`
		}
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			return args.Method + " " + args.URL + "\n\n" + args.Body
		}
	case "apt_install":
		if args, err := parseAptArgs([]byte(tc.Arguments)); err == nil {
			return strings.Join(args.Packages, " ") + "\n\nWhy: " + args.Reason
		}
	case "ssh_exec":
		var args struct {
			Host    string `json:"host"`
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err == nil {
			return args.Host + "$ " + args.Command
		}
	}
	return tc.Arguments
}

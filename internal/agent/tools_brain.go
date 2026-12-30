package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	defaultSearchLimit = 10
	maxSearchLimit     = 20
	overCapSuffix      = "; MEMORY.md is over 8 KB, move details into topics with memory_move"
)

var errNoBrain = errors.New("memory is not available")

func brainAvailable(a *Agent) error {
	if a.Brain == nil {
		return errNoBrain
	}
	return nil
}

func memoryRead(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args struct {
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if args.Topic != "" {
		_, body, err := a.Brain.Topic(args.Topic)
		if err != nil {
			return "", err
		}
		return Truncate(body), nil
	}
	mem, err := a.Brain.Memory()
	if err != nil {
		return "", err
	}
	return Truncate(mem), nil
}

type memoryAppendArgs struct {
	Text        string `json:"text"`
	Topic       string `json:"topic"`
	Description string `json:"description"`
}

type memoryReplaceArgs struct {
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
	Topic   string `json:"topic"`
}

// memoryPreview is what the approval card shows of a write: where it goes, then
// the exact text.
func memoryPreview(topic, description, text string) string {
	if topic == "" {
		return text
	}
	head := "Topic: " + topic
	if description != "" {
		head += "\nAbout: " + description
	}
	return head + "\n\n" + text
}

func memoryAppend(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args memoryAppendArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if args.Topic != "" {
		if err := a.Brain.AppendTopic(args.Topic, args.Description, args.Text); err != nil {
			return "", err
		}
		return "appended to topic " + args.Topic, nil
	}
	over, err := a.Brain.AppendMemory(args.Text)
	if err != nil {
		return "", err
	}
	if over {
		return "appended" + overCapSuffix, nil
	}
	return "appended", nil
}

func memoryReplace(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args memoryReplaceArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if args.Topic != "" {
		if err := a.Brain.ReplaceTopic(args.Topic, args.OldText, args.NewText); err != nil {
			return "", err
		}
		return "replaced in topic " + args.Topic, nil
	}
	over, err := a.Brain.ReplaceMemory(args.OldText, args.NewText)
	if err != nil {
		return "", err
	}
	if over {
		return "replaced" + overCapSuffix, nil
	}
	return "replaced", nil
}

func memoryMove(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args memoryAppendArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	over, err := a.Brain.MoveMemory(args.Text, args.Topic, args.Description)
	if err != nil {
		return "", err
	}
	done := "moved to topic " + args.Topic
	if over {
		done += overCapSuffix
	}
	return done, nil
}

func skillLoad(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	body, err := a.Brain.LoadSkill(args.Name)
	if err != nil {
		return "", err
	}
	return Truncate(body), nil
}

func skillSave(_ context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if err := brainAvailable(a); err != nil {
		return "", err
	}
	var args struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Body        string `json:"body"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if err := a.Brain.SaveSkill(args.Name, args.Description, args.Body); err != nil {
		return "", err
	}
	return "saved skill " + args.Name, nil
}

func sessionSearch(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if a.Store == nil {
		return "", errors.New("session search is not available")
	}
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "", errors.New("query must not be empty")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	hits, err := a.Store.SearchMessages(ctx, phraseQuery(query), limit)
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "no matches", nil
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "session %s message %d: %s\n", h.SessionID, h.MessageID, h.Snippet)
	}
	return Truncate(b.String()), nil
}

func phraseQuery(q string) string {
	return `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
}

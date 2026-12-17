package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

const (
	keepMessages        = 6
	compactThreshold    = 0.75
	defaultContextToks  = 128000
	autoTitleRunes      = 60
	defaultSessionTitle = "New session"
	systemPrompt        = "You are Jammy, an autonomous assistant working inside a sandboxed Linux workspace. " +
		"Use the tools to inspect, build and run things, and verify your work before reporting. " +
		"Be concise and report what you ran and what happened."
)

type LLM interface {
	StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error)
}

type Event struct {
	Type       string  `json:"type"`
	SessionID  string  `json:"session_id,omitempty"`
	Text       string  `json:"text,omitempty"`
	ToolCallID string  `json:"tool_call_id,omitempty"`
	Name       string  `json:"name,omitempty"`
	Arguments  string  `json:"arguments,omitempty"`
	TokensIn   int     `json:"tokens_in,omitempty"`
	TokensOut  int     `json:"tokens_out,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
}

type Agent struct {
	Store         *store.Store
	LLM           LLM
	Workspace     Workspace
	Config        *config.Holder
	ContextTokens int
}

func (a *Agent) contextBudget() int {
	if a.ContextTokens > 0 {
		return a.ContextTokens
	}
	return defaultContextToks
}

func textMessage(role schemas.ChatMessageRole, text string) schemas.ChatMessage {
	return schemas.ChatMessage{Role: role, Content: &schemas.ChatMessageContent{ContentStr: &text}}
}

func messageText(m schemas.ChatMessage) string {
	if m.Content != nil && m.Content.ContentStr != nil {
		return *m.Content.ContentStr
	}
	return ""
}

func autoTitle(prompt string) string {
	joined := strings.Join(strings.Fields(prompt), " ")
	r := []rune(joined)
	if len(r) > autoTitleRunes {
		joined = string(r[:autoTitleRunes])
	}
	return joined
}

func (a *Agent) persist(ctx context.Context, sessionID string, m schemas.ChatMessage, turn llm.Turn) error {
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	rec := store.Message{
		SessionID:   sessionID,
		Role:        string(m.Role),
		Text:        messageText(m),
		PayloadJSON: string(payload),
		TokensIn:    turn.TokensIn,
		TokensOut:   turn.TokensOut,
		CostUSD:     turn.CostUSD,
	}
	if m.ChatToolMessage != nil && m.ToolCallID != nil {
		rec.ToolCallID = *m.ToolCallID
	}
	_, err = a.Store.AddMessage(ctx, rec)
	return err
}

type loaded struct {
	ids  []int64
	msgs []schemas.ChatMessage
}

func (a *Agent) load(ctx context.Context, sess store.Session) (loaded, error) {
	rows, err := a.Store.Messages(ctx, sess.ID, sess.CompactedBeforeID)
	if err != nil {
		return loaded{}, err
	}
	var l loaded
	for _, r := range rows {
		var m schemas.ChatMessage
		if err := json.Unmarshal([]byte(r.PayloadJSON), &m); err != nil {
			return loaded{}, fmt.Errorf("message %d: %w", r.ID, err)
		}
		l.ids = append(l.ids, r.ID)
		l.msgs = append(l.msgs, m)
	}
	return l, nil
}

func (a *Agent) request(sess store.Session, history []schemas.ChatMessage) []schemas.ChatMessage {
	system := systemPrompt + "\nWorking directory: " + sess.WorkingDir
	if sess.CompactionSummary != "" {
		system += "\n\nSummary of the earlier conversation:\n" + sess.CompactionSummary
	}
	return append([]schemas.ChatMessage{textMessage(schemas.ChatMessageRoleSystem, system)}, history...)
}

func estimateTokens(msgs []schemas.ChatMessage) int {
	n := 0
	for _, m := range msgs {
		b, _ := json.Marshal(m)
		n += len(b)
	}
	return n / 4
}

func (a *Agent) Run(ctx context.Context, sessionID, prompt string, emit func(Event)) error {
	sess, err := a.Store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	maxSteps := a.Config.Load().MaxSteps
	if maxSteps <= 0 {
		maxSteps = 25
	}
	if err := a.persist(ctx, sessionID, textMessage(schemas.ChatMessageRoleUser, prompt), llm.Turn{}); err != nil {
		return err
	}
	if sess.Title == defaultSessionTitle {
		msgs, err := a.Store.Messages(ctx, sessionID, 0)
		if err != nil {
			return err
		}
		if len(msgs) == 1 {
			if title := autoTitle(prompt); title != "" {
				if err := a.Store.RenameSession(ctx, sessionID, title); err != nil {
					return err
				}
				emit(Event{Type: "session_updated", SessionID: sessionID, Text: title})
			}
		}
	}
	tools := ToolDefs()

	for step := 0; step < maxSteps; step++ {
		hist, err := a.load(ctx, sess)
		if err != nil {
			return err
		}
		if estimateTokens(hist.msgs) > int(float64(a.contextBudget())*compactThreshold) {
			if sess, err = a.compact(ctx, sess, hist); err != nil {
				return fmt.Errorf("compaction: %w", err)
			}
			if hist, err = a.load(ctx, sess); err != nil {
				return err
			}
		}

		turn, err := a.LLM.StreamTurn(ctx, sess.Provider, sess.Model, a.request(sess, hist.msgs), tools, func(d string) {
			emit(Event{Type: "token_delta", SessionID: sessionID, Text: d})
		})
		if err != nil {
			return err
		}
		for i := range turn.ToolCalls {
			if turn.ToolCalls[i].ID == "" {
				turn.ToolCalls[i].ID = fmt.Sprintf("call_%d_%d", step, i)
			}
		}
		if err := a.persist(ctx, sessionID, turn.Message(), turn); err != nil {
			return err
		}
		emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})

		if len(turn.ToolCalls) == 0 {
			emit(Event{Type: "turn_done", SessionID: sessionID})
			return nil
		}
		for _, tc := range turn.ToolCalls {
			emit(Event{Type: "tool_start", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
			result := RunTool(ctx, a.Workspace, tc.Name, tc.Arguments, sess.WorkingDir)
			if err := ctx.Err(); err != nil {
				return err
			}
			emit(Event{Type: "tool_output", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Text: result})
			msg := textMessage(schemas.ChatMessageRoleTool, result)
			id := tc.ID
			msg.ChatToolMessage = &schemas.ChatToolMessage{ToolCallID: &id}
			if err := a.persist(ctx, sessionID, msg, llm.Turn{}); err != nil {
				return err
			}
			emit(Event{Type: "tool_end", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name})
		}
	}
	emit(Event{Type: "error", SessionID: sessionID, Text: fmt.Sprintf("stopped after %d steps", maxSteps)})
	emit(Event{Type: "turn_done", SessionID: sessionID})
	return nil
}

func (a *Agent) compact(ctx context.Context, sess store.Session, hist loaded) (store.Session, error) {
	cut := -1
	for i := len(hist.msgs) - keepMessages; i > 0; i-- {
		if hist.msgs[i].Role == schemas.ChatMessageRoleUser {
			cut = i
			break
		}
	}
	if cut <= 0 {
		return sess, nil
	}
	var b strings.Builder
	for _, m := range hist.msgs[:cut] {
		fmt.Fprintf(&b, "[%s] %s\n", m.Role, Truncate(messageText(m)))
	}
	ask := []schemas.ChatMessage{
		textMessage(schemas.ChatMessageRoleSystem, "Summarize the conversation so far for your own later use. Keep decisions, file paths, commands run, results and open tasks. Be dense."),
		textMessage(schemas.ChatMessageRoleUser, sess.CompactionSummary+"\n"+b.String()),
	}
	turn, err := a.LLM.StreamTurn(ctx, sess.Provider, sess.Model, ask, nil, func(string) {})
	if err != nil {
		return sess, err
	}
	if err := a.Store.SetCompaction(ctx, sess.ID, turn.Text, hist.ids[cut]-1); err != nil {
		return sess, err
	}
	return a.Store.GetSession(ctx, sess.ID)
}

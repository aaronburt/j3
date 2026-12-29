package agent

// The steps of a turn, in the order execute takes them.

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

// flushSteers ends the run and saves whatever the user sent that it never read.
func (a *Agent) flushSteers(ctx context.Context, sessionID string, run *steerRun, emit func(Event)) {
	remaining := a.detachRun(sessionID, run)
	if len(remaining) == 0 {
		return
	}
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	for _, in := range remaining {
		if err := a.persistUserInput(flushCtx, sessionID, in, emit); err == nil {
			emit(Event{Type: "steer_applied", SessionID: sessionID})
		}
	}
}

// titleSession names a new chat after its first message.
func (a *Agent) titleSession(ctx context.Context, sess store.Session, opts runOptions, emit func(Event)) error {
	if sess.Title != defaultSessionTitle {
		return nil
	}
	msgs, err := a.Store.Messages(ctx, opts.sessionID, 0)
	if err != nil {
		return err
	}
	if len(msgs) != 1 {
		return nil
	}
	titleSource := strings.TrimSpace(opts.prompt)
	if (titleSource == "" || titleSource == attachmentOnlyPrompt) && len(opts.attachments) > 0 {
		titleSource = opts.attachments[0].Name
	}
	title := autoTitle(titleSource)
	if title == "" {
		return nil
	}
	if err := a.Store.RenameSession(ctx, opts.sessionID, title); err != nil {
		return err
	}
	emit(Event{Type: "session_updated", SessionID: opts.sessionID, Text: title})
	return nil
}

// turnTools lists the tools this kind of run may use.
func (a *Agent) turnTools(ctx context.Context, opts runOptions, unattended bool) []schemas.ChatTool {
	tools := a.toolDefs(ctx)
	if previousReportFrom(ctx) != "" && !opts.subagent {
		tools = append(tools, toolTable["previous_report"].def)
	}
	without := func(name string) {
		tools = slices.DeleteFunc(tools, func(t schemas.ChatTool) bool { return t.Function != nil && t.Function.Name == name })
	}
	if opts.subagent {
		without("subagent_run")
	}
	if opts.headless || opts.subagent || (unattended && !a.hasGoal(ctx, opts.sessionID)) {
		// Nobody is there to read a card: these runs end in a report.
		without("show_card")
	}
	return tools
}

// stepBudget caps the model calls in a turn. A limit of zero means no cap: a chat
// turn or goal check-in runs until the model is finished or the user stops it.
// Scheduled jobs and subagents pass one. A /goal turn may have its cap extended.
type stepBudget struct {
	limit, extendBy           int
	extensions, maxExtensions int
}

func (a *Agent) stepBudget(opts runOptions) stepBudget {
	if !opts.goal {
		return stepBudget{limit: opts.maxSteps}
	}
	limit, extendBy, maxExtensions := a.Config.Load().GoalLimits()
	return stepBudget{limit: limit, extendBy: extendBy, maxExtensions: maxExtensions}
}

func (b stepBudget) spent(step int) bool { return b.limit > 0 && step >= b.limit }

func (b stepBudget) canExtend() bool { return b.extensions < b.maxExtensions }

// extendGoal asks the classifier whether a /goal turn that has spent its steps
// should go on. When it should not, the turn is ended here and reported false.
func (a *Agent) extendGoal(ctx context.Context, sess store.Session, budget *stepBudget, step int, emit func(Event)) (bool, error) {
	hist, err := a.load(ctx, sess)
	if err != nil {
		return false, err
	}
	ok, reason, err := a.goalExtend(ctx, sess, hist.msgs)
	if err != nil {
		return false, err
	}
	if !ok {
		emit(Event{Type: "error", SessionID: sess.ID, Text: fmt.Sprintf("goal stopped after %d steps: %s", step, reason)})
		emit(Event{Type: "turn_done", SessionID: sess.ID})
		return false, nil
	}
	budget.extensions++
	budget.limit += budget.extendBy
	emit(Event{Type: "goal_extended", SessionID: sess.ID, Text: fmt.Sprintf("Goal extended by %d steps (%d/%d): %s", budget.extendBy, budget.extensions, budget.maxExtensions, reason)})
	return true, nil
}

// loadCompacted loads the history, summarising its start first when it has
// grown past limit. The returned session carries the new summary.
func (a *Agent) loadCompacted(ctx context.Context, sess store.Session, limit int) (store.Session, loaded, error) {
	hist, err := a.load(ctx, sess)
	if err != nil {
		return sess, hist, err
	}
	if a.countTokens(ctx, sess, hist.msgs) <= limit {
		return sess, hist, nil
	}
	if sess, err = a.compact(ctx, sess, hist, limit); err != nil {
		return sess, hist, fmt.Errorf("compaction: %w", err)
	}
	hist, err = a.load(ctx, sess)
	return sess, hist, err
}

// streamStep makes one model call, which a message from the user cuts short.
// It then keeps what had been said and reports steered, with no turn.
func (a *Agent) streamStep(ctx context.Context, sess store.Session, run *steerRun, history []schemas.ChatMessage, goal *goalTurn, tools []schemas.ChatTool, emit func(Event)) (llm.Turn, bool, error) {
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()
	run.setCancel(cancelStep)
	if run.hasPending() {
		cancelStep()
	}
	var streamed strings.Builder
	turn, err := streamTurn(stepCtx, a.LLM, sess.Provider, sess.Model, a.turnReasoning(ctx, sess), goal.addNotice(a.request(ctx, sess, history)), tools, func(d string) {
		streamed.WriteString(d)
		emit(Event{Type: "token_delta", SessionID: sess.ID, Text: d})
	})
	run.clearCancel()
	if err == nil {
		return turn, false, nil
	}
	if ctx.Err() != nil || stepCtx.Err() == nil || !run.hasPending() {
		return llm.Turn{}, false, err
	}
	if text := streamed.String(); strings.TrimSpace(text) != "" {
		partial := llm.Turn{Text: text}
		if err := a.persist(ctx, sess.ID, partial.Message(), llm.Turn{}); err != nil {
			return llm.Turn{}, false, err
		}
	}
	return llm.Turn{}, true, nil
}

// redoStep is how far to move the step count back after a message from the user
// restarted a step, so restarts don't use up the budget, up to a limit.
func redoStep(restarts *int) int {
	if *restarts >= maxSteerRestarts {
		return 0
	}
	*restarts++
	return 1
}

// identifyToolCalls gives every call an id that its result can be saved under.
func (a *Agent) identifyToolCalls(ctx context.Context, sessionID string, step int, calls []llm.ToolCall) error {
	for i := range calls {
		tc := &calls[i]
		if tc.Name == "show_card" && tc.ID != "" {
			// An answer names its card by this id, so it must be the only one.
			used, err := a.Store.HasToolResult(ctx, sessionID, tc.ID)
			if err != nil {
				return err
			}
			if used || slices.ContainsFunc(calls[:i], func(o llm.ToolCall) bool { return o.ID == tc.ID }) {
				tc.ID = ""
			}
		}
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%s_%d_%d_%s", sessionID, step, i, rand.Text())
		}
	}
	return nil
}

// runToolCalls runs a turn's calls in order and saves each result. It reports
// whether cards are the whole reply: one asks a question, or all are cards.
func (a *Agent) runToolCalls(ctx context.Context, sess store.Session, headless bool, history []schemas.ChatMessage, calls []llm.ToolCall, goal *goalTurn, emit func(Event)) (bool, error) {
	sessionID := sess.ID
	asked, cards := false, 0
	for i, tc := range calls {
		emit(Event{Type: "tool_start", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
		result, approved, err := a.runToolCall(ctx, sess, headless, history, tc, goal, emit)
		if err != nil {
			// Every call needs a result, or the history can't be sent again.
			return false, a.abortToolCalls(ctx, sessionID, calls[i:], err)
		}
		extras := messageExtras{Approved: approved}
		card := shownCard(tc, result)
		if card != nil {
			extras.Card = &card.Card
			cards++
		}
		emit(Event{Type: "tool_output", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Text: result, Card: card})
		if err := a.persistToolMessage(ctx, sessionID, tc.ID, result, extras); err != nil {
			return false, err
		}
		if card != nil && card.asks() {
			asked, goal.card = true, true
			if goal.state == store.StateNeedsUser {
				// The question was recorded just before its card was shown.
				if err := a.Store.SetGoalCard(ctx, sessionID, card.ID); err != nil {
					return false, err
				}
			}
		}
		emit(Event{Type: "tool_end", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name})
	}
	return asked || cards == len(calls), nil
}

// runToolCall gets approval for one call and runs it. A refused call returns
// the refusal as its result; an error means the turn can't go on.
func (a *Agent) runToolCall(ctx context.Context, sess store.Session, headless bool, history []schemas.ChatMessage, tc llm.ToolCall, goal *goalTurn, emit func(Event)) (result string, approved bool, err error) {
	result, execute, err := a.checkApproval(ctx, headless, sess, history, tc, func(e Event) {
		approved = approved || (e.Type == "approval_resolved" && e.Text == "approved")
		emit(e)
	})
	if err != nil {
		return "", false, err
	}
	if execute {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		toolCtx := withSession(ctx, sess.ID)
		toolCtx = withCostEmitter(toolCtx, func(tokensIn, tokensOut int, costUSD float64) {
			emit(Event{Type: "cost_update", SessionID: sess.ID, TokensIn: tokensIn, TokensOut: tokensOut, CostUSD: costUSD})
		})
		result = a.RunTool(toolCtx, tc.Name, tc.Arguments, sess.WorkingDir)
		goal.saw(tc, result)
		goal.worked(tc, result)
	}
	return result, approved, ctx.Err()
}

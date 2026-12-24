package agent

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

// closeAttempts is how often a turn that left its goal unsettled is asked how
// it ended: once, and again while goal_progress refuses the answer.
const closeAttempts = 3

const goalCloseNotice = `[Sent by the system, not the user. Your reply above is finished and has been delivered; write no other. Call goal_progress once to record where the goal now stands. The user is told only of a question given there, never of one that is only in your reply.
- needs_user, with the question: an open step cannot go on until the user answers or does something, including anything your reply asks for or that is still unanswered from before. Put everything you need in that one question.
- continue: you can do more now without the user, or they have just given you what you asked for.
- waiting: only something other than the user holds up the open steps.
With needs_user and waiting, list every open step in open_steps. Tick off with completed_steps any step whose work is already done, with its proof.
- done: the whole goal is achieved.]`

// goalTurn follows a turn in a saved goal's chat, so that it cannot end
// blocked on the user without the goal saying so.
type goalTurn struct {
	unattended bool
	// asked is the question that was open when the user last wrote or the
	// check-in began.
	asked string
	// state is what goal_progress recorded since then.
	state string
	// card is set once a card has asked the user something since then.
	card bool
	// did lists the tool calls made since the turn began, for the review.
	did []string
	// notice is for the model's next call only.
	notice string
	// sentBack counts how often the review sent the check-in back to work, and
	// busy is whether it has used a tool since the last time.
	sentBack int
	busy     bool
}

// newInput notes the open question at the start of a turn, and again when the
// user writes during it: what was recorded before does not cover the new message.
func (t *goalTurn) newInput(ctx context.Context, a *Agent, sessionID string) {
	t.state, t.card = "", false
	if g, err := a.Store.GoalBySession(ctx, sessionID); err == nil && g.Question != "" {
		t.asked = g.Question
	}
}

// saw notes the state that an accepted goal_progress call gave.
func (t *goalTurn) saw(tc llm.ToolCall, result string) {
	if tc.Name != "goal_progress" || !strings.HasPrefix(result, "recorded") {
		return
	}
	var in struct {
		State    string `json:"state"`
		Question string `json:"question"`
	}
	if json.Unmarshal([]byte(tc.Arguments), &in) != nil {
		return
	}
	if state := goalState(in.State, strings.TrimSpace(in.Question)); state != "" {
		t.state = state
	}
}

// unsettled reports whether the goal may be blocked on the user without saying so.
func (t *goalTurn) unsettled(reply string) bool {
	if t.card && t.state != store.StateNeedsUser && t.state != store.GoalDone {
		return true
	}
	switch t.state {
	case "":
		return t.unattended || t.asked != ""
	case store.StateWaiting:
		return t.asked != "" || endsWithQuestion(reply)
	}
	return false
}

// endsWithQuestion reports whether the last line of a reply asks something.
func endsWithQuestion(reply string) bool {
	reply = strings.TrimSpace(reply)
	return strings.Contains(reply[strings.LastIndex(reply, "\n")+1:], "?")
}

// closeGoalTurn runs when the model has finished replying in a goal's chat. If
// the goal is unsettled it asks the model to record a state, in an exchange
// that is not kept in the chat. again is true when a check-in stopped too early
// and is to go on working.
func (a *Agent) closeGoalTurn(ctx context.Context, sess store.Session, t *goalTurn, reply string, emit func(Event)) (again bool, err error) {
	g, err := a.Store.GoalBySession(ctx, sess.ID)
	if err != nil {
		return false, nil
	}
	if g.Status != store.GoalActive {
		if t.unattended && t.state == store.GoalDone {
			return a.reviewCheckin(ctx, sess, t, reply)
		}
		return false, nil
	}
	if t.unsettled(reply) && a.Config.Load().Policy("goal_progress") == "auto" {
		if err := a.askGoalState(ctx, sess, t, emit); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			log.Printf("goal %s: ask for its state: %v", g.ID, err)
		}
	}
	if !t.unattended {
		// The user wrote and nothing says the question still stands: take it as
		// answered, which lets the heartbeat go on.
		if t.asked != "" && t.state == "" {
			return false, a.Store.ClearGoalQuestion(ctx, sess.ID)
		}
		return false, nil
	}
	if again, err := a.reviewCheckin(ctx, sess, t, reply); again || err != nil {
		return again, err
	}
	if g, err = a.Store.GoalBySession(ctx, sess.ID); err != nil || g.Question == "" || !IsNothingToReport(reply) {
		return false, nil
	}
	// The notification leads to this chat, so the question must be in it.
	return false, a.persist(ctx, sess.ID, textMessage(schemas.ChatMessageRoleAssistant, g.Question), llm.Turn{})
}

func (a *Agent) askGoalState(ctx context.Context, sess store.Session, t *goalTurn, emit func(Event)) error {
	hist, err := a.load(ctx, sess)
	if err != nil {
		return err
	}
	notice := goalCloseNotice
	if t.asked != "" {
		notice += "\n\nThe question that was open before this turn: " + t.asked
	}
	msgs := append(a.request(ctx, sess, hist.msgs), textMessage(schemas.ChatMessageRoleUser, notice))
	tools := []schemas.ChatTool{toolTable["goal_progress"].def}
	for range closeAttempts {
		turn, err := streamTurn(ctx, a.LLM, sess.Provider, sess.Model, a.turnReasoning(ctx, sess), msgs, tools, func(string) {})
		if err != nil {
			return err
		}
		emit(Event{Type: "cost_update", SessionID: sess.ID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})
		for i := range turn.ToolCalls {
			if turn.ToolCalls[i].ID == "" {
				turn.ToolCalls[i].ID = "goal_state"
			}
		}
		msgs = append(msgs, turn.Message())
		for _, tc := range turn.ToolCalls {
			result := "error: only goal_progress can be called now"
			if tc.Name == "goal_progress" {
				result = a.RunTool(withSession(ctx, sess.ID), tc.Name, tc.Arguments, sess.WorkingDir)
				t.saw(tc, result)
			}
			msg, id := textMessage(schemas.ChatMessageRoleTool, result), tc.ID
			msg.ChatToolMessage = &schemas.ChatToolMessage{ToolCallID: &id}
			msgs = append(msgs, msg)
		}
		if t.state != "" {
			return nil
		}
		if len(turn.ToolCalls) == 0 {
			msgs = append(msgs, textMessage(schemas.ChatMessageRoleUser, "[Call goal_progress with a state.]"))
		}
	}
	return nil
}

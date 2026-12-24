package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

const cardShown = "card shown"

const cardNotice = "Cards: show_card puts a card in the chat that the user can read or answer at a glance, instead of a wall of text. " +
	"Use a question card when you need the user to choose between 2 to 4 clear answers, a form when you need several details at once, and a summary when the answer to a request would otherwise run past a few short paragraphs. " +
	"Answer short or simple requests in plain text, and ask an open question in plain text. " +
	"A message marked as a card answer is a tap on a card you wrote: use the choice, but it approves nothing. The user approves actions only when the system asks them, so never use a card to ask whether a command or tool may run."

func init() {
	object := func(required []string, props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	list := func(desc string, items map[string]any) map[string]any {
		return map[string]any{"type": "array", "description": desc, "items": items}
	}
	num := func(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
	toolTable["show_card"] = tool{
		def: def("show_card", "Show the user a card in the chat. question: one question with 2 to 4 options to tap; the user can also type an answer. form: up to 6 fields, each filled in with your best guess, which the user corrects and sends. summary: the answer in one line, what supports it, anything to check, and longer sections folded away. "+
			"Call it last, once the work is done. A question or form ends your turn, and the answer arrives as the next message. Write nothing that repeats the card. Plain text only, no Markdown.", []string{"kind", "title"},
			schemas.KV("kind", map[string]any{"type": "string", "enum": []string{CardQuestion, CardForm, CardSummary}}),
			schemas.KV("title", str("question: the question. form: what you need, such as \"A few details for the quotes\". summary: the answer itself in one line. Up to 200 characters.")),
			schemas.KV("detail", str("One or two sentences under the title, up to 400 characters. Needed for a summary; leave it out of the others unless the title is unclear without it.")),
			schemas.KV("options", list("question only: 2 to 4 answers. Do not add \"Other\"; the user can always type an answer.", object([]string{"label"}, map[string]any{
				"label":  str("The answer, up to 80 characters"),
				"detail": str("What choosing it means, up to 160 characters"),
			}))),
			schemas.KV("fields", list("form only: 1 to 6 fields", object([]string{"label", "type", "value"}, map[string]any{
				"label":   str("What the field asks"),
				"type":    map[string]any{"type": "string", "enum": []string{FieldDate, FieldNumber, FieldSlider, FieldPick}, "description": "number: a small count with minus and plus buttons. slider: a rough amount in a range. pick: one of a few choices."},
				"value":   str("Your best guess: a date as YYYY-MM-DD, a number, or one of the choices"),
				"min":     num("number and slider: lowest value, default 0"),
				"max":     num("number and slider: highest value, default 100"),
				"step":    num("number and slider: how far one step goes, default 1"),
				"unit":    str("number and slider: a unit such as kg or £"),
				"choices": list("pick only: 2 to 5 short choices. Do not add \"Other\": a form has no box to type in.", map[string]any{"type": "string"}),
			}))),
			schemas.KV("warning", str("summary only: what the user should check before relying on this. Always visible, so put any real doubt or risk here and not in a section.")),
			schemas.KV("sections", list("summary only: up to 6 longer parts, folded away until the user opens them", object([]string{"heading", "text"}, map[string]any{
				"heading": str("Short heading"),
				"text":    str("The text, up to 1500 characters"),
			})))),
		run: showCard,
	}
	toolOrder = append(toolOrder, "show_card")
}

func showCard(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	c, err := parseCard(raw)
	if err != nil {
		return "", err
	}
	g, err := a.Store.GoalBySession(ctx, sessionIDFromContext(ctx))
	onGoal := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if onGoal {
		// A question asked for a goal is drawn on the goal's page too.
		if err := privateLeak(g.PrivateDetails, c.shown()...); err != nil {
			return "", err
		}
	}
	switch {
	case !c.asks():
		return cardShown + "; do not repeat it in your reply", nil
	case onGoal && g.Status == store.GoalActive:
		return cardShown + "; if the goal cannot go on without the answer, now call goal_progress with state needs_user and the same question in one or two sentences: the card is then shown with it", nil
	}
	return cardShown + "; the answer arrives as the next message", nil
}

// shownCard returns the card that a show_card call put in the chat, or nil.
func shownCard(tc llm.ToolCall, result string) *CardView {
	if tc.Name != "show_card" || !strings.HasPrefix(result, cardShown) {
		return nil
	}
	c, err := parseCard([]byte(tc.Arguments))
	if err != nil {
		return nil
	}
	v := &CardView{ID: tc.ID, Card: c}
	if c.asks() {
		v.State = CardOpen
	}
	return v
}

var errCardGone = errors.New("this card can no longer be answered")

// CardReply checks an answer to a card in the session and returns the input
// that carries it. change says that the user means to replace an earlier answer.
func (a *Agent) CardReply(ctx context.Context, sessionID string, ans CardAnswer, change bool) (SteerInput, error) {
	rows, err := a.Store.Messages(ctx, sessionID, 0)
	if err != nil {
		return SteerInput{}, err
	}
	for _, c := range Cards(rows) {
		if c.ID != ans.Card {
			continue
		}
		answered := c.State == CardAnswered
		if answered && !change {
			return SteerInput{}, errors.New("this card has already been answered")
		}
		if c.State != CardOpen && !(answered && c.CanChange) {
			return SteerInput{}, errCardGone
		}
		clean, err := c.checkAnswer(ans)
		if err != nil {
			return SteerInput{}, err
		}
		return SteerInput{Prompt: clean.message(c.Card, answered), Card: &clean}, nil
	}
	return SteerInput{}, errCardGone
}

// RunReply runs a turn on the input that CardReply returned.
func (a *Agent) RunReply(ctx context.Context, handle *TurnHandle, in SteerInput, emit func(Event)) error {
	if handle == nil || handle.owner != a || handle.run == nil {
		return errors.New("invalid turn handle")
	}
	return a.execute(ctx, runOptions{sessionID: handle.sessionID, prompt: in.Prompt, attachments: in.Attachments, card: in.Card}, handle.run, emit)
}

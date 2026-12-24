package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/store"
)

// A card is one of a fixed set of templates that the model fills in and the
// apps draw natively: the model supplies text and values, never markup. It is
// stored with the result of the show_card call, and an answer is stored with
// the user message that carries it, so a card's state follows from the chat.

const (
	CardQuestion = "question"
	CardForm     = "form"
	CardSummary  = "summary"

	FieldDate   = "date"
	FieldNumber = "number"
	FieldSlider = "slider"
	FieldPick   = "pick"

	maxCardTitle    = 200
	maxCardDetail   = 400
	maxCardLabel    = 80
	maxCardHint     = 160
	maxCardOptions  = 4
	maxCardChoices  = 5
	maxCardFields   = 6
	maxCardSections = 6
	maxCardSection  = 1500
	maxCardUnit     = 12
	maxCardNumber   = 1e9
	// maxCardAnswer bounds an answer the user types on a card.
	maxCardAnswer = 4000
)

type Card struct {
	Kind     string        `json:"kind"`
	Title    string        `json:"title"`
	Detail   string        `json:"detail,omitempty"`
	Options  []CardOption  `json:"options,omitempty"`
	Fields   []CardField   `json:"fields,omitempty"`
	Warning  string        `json:"warning,omitempty"`
	Sections []CardSection `json:"sections,omitempty"`
}

type CardOption struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// CardField is one line of a form. Value is the model's guess, in the form an
// answer takes: a date as YYYY-MM-DD, a number in digits, or a choice's text.
type CardField struct {
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Value   string   `json:"value"`
	Min     float64  `json:"min"`
	Max     float64  `json:"max"`
	Step    float64  `json:"step"`
	Unit    string   `json:"unit,omitempty"`
	Choices []string `json:"choices,omitempty"`
}

type CardSection struct {
	Heading string `json:"heading"`
	Text    string `json:"text"`
}

// CardAnswer is what the user did with a card. Exactly one of Option, Text and
// Values is set.
type CardAnswer struct {
	// Card is the id of the show_card call.
	Card string `json:"card"`
	// Option is the number of the tapped option, from 1.
	Option int `json:"option,omitempty"`
	// Text is an answer that the user typed instead.
	Text string `json:"text,omitempty"`
	// Values holds a form's answers, in the order of its fields.
	Values []string `json:"values,omitempty"`
}

// flexText accepts a string, a number or a boolean: models write a field's
// starting value as any of them.
type flexText string

func (t *flexText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = flexText(s)
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*t = flexText(n.String())
		return nil
	}
	return errors.New("value must be text or a number")
}

type cardInput struct {
	Kind    string       `json:"kind"`
	Title   string       `json:"title"`
	Detail  string       `json:"detail"`
	Options []CardOption `json:"options"`
	Fields  []struct {
		Label   string   `json:"label"`
		Type    string   `json:"type"`
		Value   flexText `json:"value"`
		Min     *float64 `json:"min"`
		Max     *float64 `json:"max"`
		Step    *float64 `json:"step"`
		Unit    string   `json:"unit"`
		Choices []string `json:"choices"`
	} `json:"fields"`
	Warning  string        `json:"warning"`
	Sections []CardSection `json:"sections"`
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func cardText(name, s string, most int, required bool) error {
	n := utf8.RuneCountInString(s)
	if required && n == 0 {
		return fmt.Errorf("%s is missing", name)
	}
	if n > most {
		return fmt.Errorf("%s is %d characters; the most is %d", name, n, most)
	}
	return nil
}

// parseCard checks the arguments of show_card and returns the card to draw.
func parseCard(raw []byte) (Card, error) {
	var in cardInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return Card{}, err
	}
	c := Card{Kind: strings.TrimSpace(in.Kind), Title: oneLine(in.Title), Detail: strings.TrimSpace(in.Detail)}
	if err := errors.Join(cardText("title", c.Title, maxCardTitle, true), cardText("detail", c.Detail, maxCardDetail, false)); err != nil {
		return Card{}, err
	}
	switch c.Kind {
	case CardQuestion:
		if len(in.Options) < 2 || len(in.Options) > maxCardOptions {
			return Card{}, fmt.Errorf("a question card has 2 to %d options", maxCardOptions)
		}
		var seen []string
		for i, o := range in.Options {
			o.Label, o.Detail = oneLine(o.Label), oneLine(o.Detail)
			name := fmt.Sprintf("option %d", i+1)
			if err := errors.Join(cardText(name+" label", o.Label, maxCardLabel, true), cardText(name+" detail", o.Detail, maxCardHint, false)); err != nil {
				return Card{}, err
			}
			if slices.Contains(seen, o.Label) {
				return Card{}, fmt.Errorf("two options say %q", o.Label)
			}
			seen = append(seen, o.Label)
			c.Options = append(c.Options, o)
		}
	case CardForm:
		if len(in.Fields) == 0 || len(in.Fields) > maxCardFields {
			return Card{}, fmt.Errorf("a form has 1 to %d fields", maxCardFields)
		}
		for i, f := range in.Fields {
			field := CardField{Label: oneLine(f.Label), Type: strings.TrimSpace(f.Type), Value: strings.TrimSpace(string(f.Value)), Unit: oneLine(f.Unit)}
			name := fmt.Sprintf("field %d", i+1)
			if err := errors.Join(cardText(name+" label", field.Label, maxCardLabel, true), cardText(name+" unit", field.Unit, maxCardUnit, false)); err != nil {
				return Card{}, err
			}
			if field.Type == FieldPick {
				field.Unit = ""
				for _, choice := range f.Choices {
					choice = oneLine(choice)
					if err := cardText(name+" choice", choice, maxCardLabel, true); err != nil {
						return Card{}, err
					}
					if slices.Contains(field.Choices, choice) {
						return Card{}, fmt.Errorf("%s has %q twice", name, choice)
					}
					field.Choices = append(field.Choices, choice)
				}
				if len(field.Choices) < 2 || len(field.Choices) > maxCardChoices {
					return Card{}, fmt.Errorf("%s needs 2 to %d choices", name, maxCardChoices)
				}
				field.Value = oneLine(field.Value)
			}
			if field.Type == FieldNumber || field.Type == FieldSlider {
				field.Max, field.Step = 100, 1
				for _, set := range []struct {
					to   *float64
					from *float64
				}{{&field.Min, f.Min}, {&field.Max, f.Max}, {&field.Step, f.Step}} {
					if set.from != nil {
						*set.to = *set.from
					}
				}
				if field.Min < -maxCardNumber || field.Max > maxCardNumber || field.Min >= field.Max || field.Step <= 0 || field.Step > field.Max-field.Min {
					return Card{}, fmt.Errorf("%s needs min below max and a step that fits between them", name)
				}
			}
			value, err := field.check(field.Value)
			if err != nil {
				return Card{}, fmt.Errorf("%s: its starting value %w", name, err)
			}
			field.Value = value
			c.Fields = append(c.Fields, field)
		}
	case CardSummary:
		c.Warning = strings.TrimSpace(in.Warning)
		if err := cardText("warning", c.Warning, maxCardDetail, false); err != nil {
			return Card{}, err
		}
		if c.Detail == "" {
			return Card{}, errors.New("a summary needs a detail: one or two sentences that support the title")
		}
		if len(in.Sections) > maxCardSections {
			return Card{}, fmt.Errorf("a summary has at most %d sections", maxCardSections)
		}
		for i, s := range in.Sections {
			s.Heading, s.Text = oneLine(s.Heading), strings.TrimSpace(s.Text)
			name := fmt.Sprintf("section %d", i+1)
			if err := errors.Join(cardText(name+" heading", s.Heading, maxCardLabel, true), cardText(name+" text", s.Text, maxCardSection, true)); err != nil {
				return Card{}, err
			}
			c.Sections = append(c.Sections, s)
		}
	default:
		return Card{}, errors.New("kind must be question, form or summary")
	}
	return c, nil
}

// asks reports whether the card waits for an answer.
func (c Card) asks() bool { return c.Kind == CardQuestion || c.Kind == CardForm }

// shown is all the text that a card puts on screen.
func (c Card) shown() []string {
	out := []string{c.Title, c.Detail, c.Warning}
	for _, o := range c.Options {
		out = append(out, o.Label, o.Detail)
	}
	for _, f := range c.Fields {
		out = append(out, f.Label, strings.TrimSpace(f.Value+" "+f.Unit), strings.Join(f.Choices, "\n"))
	}
	for _, s := range c.Sections {
		out = append(out, s.Heading, s.Text)
	}
	return out
}

// check returns v as this field stores it, or says what is wrong with it.
func (f CardField) check(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch f.Type {
	case FieldDate:
		if _, err := time.Parse(time.DateOnly, v); err != nil {
			return "", errors.New("must be a date such as 2027-01-31")
		}
		return v, nil
	case FieldNumber, FieldSlider:
		n, err := strconv.ParseFloat(v, 64)
		// Written so that NaN fails too.
		if err != nil || !(n >= f.Min && n <= f.Max) {
			return "", fmt.Errorf("must be a number from %s to %s", number(f.Min), number(f.Max))
		}
		return number(n), nil
	case FieldPick:
		if !slices.Contains(f.Choices, v) {
			return "", errors.New("must be one of its choices")
		}
		return v, nil
	}
	return "", errors.New("needs a type of date, number, slider or pick")
}

func number(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// cardAnswerMark starts the message that stands for a tap. The options were
// written by the model, so a tap is not the user's own words: the approval
// classifier leaves marked messages out of what the user asked for. An answer
// that the user typed carries no mark. A user who types the mark themselves
// only makes their message count for less.
const cardAnswerMark = "[Card answer, tapped and not typed by the user]"

var tappedAnswer = regexp.MustCompile(`^(?:\[\d{4}-[^\]]*\] )?` + regexp.QuoteMeta(cardAnswerMark))

func isTappedAnswer(text string) bool { return tappedAnswer.MatchString(text) }

// message is the user message that stands for the answer.
func (ans CardAnswer) message(c Card, changed bool) string {
	if ans.Text != "" {
		return ans.Text
	}
	verb := "The user"
	if changed {
		verb = "The user changed their answer. They"
	}
	if ans.Option > 0 {
		return fmt.Sprintf("%s %s picked option %d on your card %q: %q", cardAnswerMark, verb, ans.Option, c.Title, c.Options[ans.Option-1].Label)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s sent your form %q with these answers:", cardAnswerMark, verb, c.Title)
	for i, f := range c.Fields {
		fmt.Fprintf(&b, "\n- %s: %s", f.Label, strings.TrimSpace(ans.Values[i]+" "+f.Unit))
	}
	return b.String()
}

// checkAnswer validates what a client sent and returns it as it is stored.
func (c Card) checkAnswer(ans CardAnswer) (CardAnswer, error) {
	ans.Text = strings.TrimSpace(ans.Text)
	out := CardAnswer{Card: ans.Card}
	switch {
	case !c.asks():
		return out, errors.New("this card takes no answer")
	case c.Kind == CardForm:
		if len(ans.Values) != len(c.Fields) || ans.Option != 0 || ans.Text != "" {
			return out, errors.New("a form needs one value for each field")
		}
		for i, f := range c.Fields {
			v, err := f.check(ans.Values[i])
			if err != nil {
				return out, fmt.Errorf("%s %w", f.Label, err)
			}
			out.Values = append(out.Values, v)
		}
	case ans.Text != "":
		if ans.Option != 0 || len(ans.Values) > 0 || utf8.RuneCountInString(ans.Text) > maxCardAnswer {
			return out, fmt.Errorf("a typed answer has at most %d characters", maxCardAnswer)
		}
		out.Text = ans.Text
	default:
		if ans.Option < 1 || ans.Option > len(c.Options) || len(ans.Values) > 0 {
			return out, errors.New("pick one of the card's options")
		}
		out.Option = ans.Option
	}
	return out, nil
}

// The states of a card that asks for an answer. A summary has none.
const (
	CardOpen     = "open"
	CardAnswered = "answered"
	// CardInChat is a card the user answered by writing a message instead.
	CardInChat = "chat"
	// CardClosed is a card that a newer one replaced.
	CardClosed = "closed"
)

// CardView is a card in a chat with what became of it.
type CardView struct {
	ID string `json:"id"`
	Card
	State  string      `json:"state,omitempty"`
	Answer *CardAnswer `json:"answer,omitempty"`
	// CanChange allows another answer: nothing has been said since, and no
	// command that followed from the first answer was approved.
	CanChange bool `json:"can_change,omitempty"`
	// fresh is set until the next message or check-in after the card.
	fresh bool
}

// messageExtras are the fields this app adds to the payload of a message.
type messageExtras struct {
	Attachments []Attachment `json:"attachments,omitempty"`
	Card        *Card        `json:"card,omitempty"`
	CardAnswer  *CardAnswer  `json:"card_answer,omitempty"`
	// Approved marks the result of a call that the user allowed.
	Approved bool `json:"approved,omitempty"`
	// Automatic marks a user message that the user did not send, such as the
	// one that starts a check-in.
	Automatic bool `json:"automatic,omitempty"`
}

// AnswerOf returns the card answer that a stored user message carries, or nil.
func AnswerOf(m store.Message) *CardAnswer {
	var x messageExtras
	if m.Role != "user" || json.Unmarshal([]byte(m.PayloadJSON), &x) != nil {
		return nil
	}
	return x.CardAnswer
}

// Cards returns the cards of a chat, oldest first.
func Cards(rows []store.Message) []*CardView {
	var cards []*CardView
	var open, answered *CardView
	for _, r := range rows {
		if r.Role != "tool" && r.Role != "user" {
			continue
		}
		var x messageExtras
		if json.Unmarshal([]byte(r.PayloadJSON), &x) != nil {
			continue
		}
		if r.Role == "tool" {
			if x.Approved && answered != nil {
				answered.CanChange = false
			}
			if x.Card == nil {
				continue
			}
			v := &CardView{ID: r.ToolCallID, Card: *x.Card, fresh: true}
			cards = append(cards, v)
			if !v.asks() {
				continue
			}
			v.State = CardOpen
			if open != nil {
				open.State = CardClosed
			}
			if answered != nil {
				answered.CanChange = false
			}
			open, answered = v, nil
			continue
		}
		for _, v := range cards {
			v.fresh = false
		}
		if x.Automatic {
			continue
		}
		var to *CardView
		if x.CardAnswer != nil {
			for _, v := range cards {
				if v.ID == x.CardAnswer.Card {
					to = v
				}
			}
		}
		if answered != nil {
			answered.CanChange = false
		}
		if open != nil && open != to {
			open.State = CardInChat
		}
		open, answered = nil, nil
		if to != nil {
			to.State, to.Answer, to.CanChange = CardAnswered, x.CardAnswer, true
			answered = to
		}
	}
	return cards
}

// openQuestionCard is the id of the unanswered card that was shown since the
// last message or check-in, or "".
func openQuestionCard(rows []store.Message) string {
	for _, c := range Cards(rows) {
		if c.fresh && c.State == CardOpen {
			return c.ID
		}
	}
	return ""
}

// GoalCard is the card that asks a goal's open question, or nil when the
// question is only text or was dealt with in the chat.
func GoalCard(g store.Goal, rows []store.Message) *CardView {
	if g.Question == "" || g.CardID == "" {
		return nil
	}
	for _, c := range Cards(rows) {
		if c.ID == g.CardID && (c.State == CardOpen || c.State == CardAnswered) {
			return c
		}
	}
	return nil
}

package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

const (
	backupCard = `{"kind":"question","title":"Which backups should go?","options":[{"label":"Keep them all"},{"label":"Delete the old ones","detail":"Frees 40 GB"}]}`
	quoteCard  = `{"kind":"form","title":"A few details","fields":[{"label":"When","type":"date","value":"2027-01-12"},{"label":"Rooms","type":"number","value":3,"min":1,"max":9},{"label":"Budget","type":"slider","value":"1200","min":500,"max":3000,"step":100,"unit":"£"},{"label":"Time","type":"pick","value":"Morning","choices":["Morning","Evening"]}]}`
)

// toolRecorder answers at once and notes which tools the first call of a run had.
type toolRecorder struct{ tools string }

func (r *toolRecorder) StreamTurn(_ context.Context, _, _ string, _ []schemas.ChatMessage, tools []schemas.ChatTool, _ func(string)) (llm.Turn, error) {
	if len(tools) > 1 {
		b, _ := json.Marshal(tools)
		r.tools = string(b)
	}
	return llm.Turn{Text: "ok"}, nil
}

func chatCards(t *testing.T, a *Agent, session string) []*CardView {
	t.Helper()
	rows, err := a.Store.Messages(context.Background(), session, 0)
	if err != nil {
		t.Fatal(err)
	}
	return Cards(rows)
}

func reply(t *testing.T, a *Agent, ans CardAnswer, change bool) {
	t.Helper()
	ctx := context.Background()
	in, err := a.CardReply(ctx, "s", ans, change)
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.BeginTurn("s")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RunReply(ctx, h, in, func(Event) {}); err != nil {
		t.Fatal(err)
	}
}

func TestParseCard(t *testing.T) {
	c, err := parseCard([]byte(quoteCard))
	if err != nil || c.Fields[1].Value != "3" || c.Fields[1].Step != 1 || c.Fields[2].Unit != "£" {
		t.Fatalf("%v %+v", err, c)
	}
	for name, raw := range map[string]string{
		"unknown kind":     `{"kind":"html","title":"x"}`,
		"no title":         `{"kind":"question","title":" ","options":[{"label":"a"},{"label":"b"}]}`,
		"one option":       `{"kind":"question","title":"x","options":[{"label":"a"}]}`,
		"same option":      `{"kind":"question","title":"x","options":[{"label":"a"},{"label":" a "}]}`,
		"long option":      `{"kind":"question","title":"x","options":[{"label":"a"},{"label":"` + strings.Repeat("b", 81) + `"}]}`,
		"no fields":        `{"kind":"form","title":"x"}`,
		"unknown field":    `{"kind":"form","title":"x","fields":[{"label":"a","type":"password","value":"b"}]}`,
		"bad date":         `{"kind":"form","title":"x","fields":[{"label":"a","type":"date","value":"next week"}]}`,
		"guess off range":  `{"kind":"form","title":"x","fields":[{"label":"a","type":"slider","value":5,"min":10,"max":20}]}`,
		"not a number":     `{"kind":"form","title":"x","fields":[{"label":"a","type":"number","value":"NaN"}]}`,
		"empty range":      `{"kind":"form","title":"x","fields":[{"label":"a","type":"number","value":1,"min":1,"max":1}]}`,
		"no such choice":   `{"kind":"form","title":"x","fields":[{"label":"a","type":"pick","value":"c","choices":["a","b"]}]}`,
		"summary, no text": `{"kind":"summary","title":"x"}`,
	} {
		if _, err := parseCard([]byte(raw)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestQuestionCardWaitsAndTakesATap(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "show_card", backupCard), {Text: "Kept."}, {Text: "Deleted."}}}
	a, _ := setup(t, script)
	var shown *CardView
	if err := a.Run(context.Background(), "s", "sort out my backups", func(e Event) {
		if e.Card != nil {
			shown = e.Card
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(script.calls) != 1 {
		t.Fatalf("the turn went on after the question: %d calls", len(script.calls))
	}
	if shown == nil || shown.ID != "c1" || shown.State != CardOpen || shown.Title != "Which backups should go?" {
		t.Fatalf("event card %+v", shown)
	}
	for name, bad := range map[string]CardAnswer{
		"no such option": {Card: "c1", Option: 3},
		"nothing":        {Card: "c1"},
		"two answers":    {Card: "c1", Option: 1, Text: "x"},
		"another card":   {Card: "c2", Option: 1},
	} {
		if _, err := a.CardReply(context.Background(), "s", bad, false); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	reply(t, a, CardAnswer{Card: "c1", Option: 1}, false)
	sent := script.calls[1]
	if got := unstamped(sent[len(sent)-1]); got != cardAnswerMark+` The user picked option 1 on your card "Which backups should go?": "Keep them all"` {
		t.Fatalf("the model was sent %q", got)
	}
	c := chatCards(t, a, "s")[0]
	if c.State != CardAnswered || c.Answer.Option != 1 || !c.CanChange {
		t.Fatalf("%+v", c)
	}
	if _, err := a.CardReply(context.Background(), "s", CardAnswer{Card: "c1", Option: 2}, false); err == nil {
		t.Fatal("a second device answered an answered card")
	}
	reply(t, a, CardAnswer{Card: "c1", Option: 2}, true)
	if c := chatCards(t, a, "s")[0]; c.Answer.Option != 2 || !c.CanChange {
		t.Fatalf("after a change: %+v", c)
	}
}

func TestFormAnswerIsCheckedAgainstTheForm(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "show_card", quoteCard), {Text: "Thanks."}}}
	a, _ := setup(t, script)
	if err := a.Run(context.Background(), "s", "get quotes", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, {"2027-01-12", "3", "1200"}, {"2027-01-12", "10", "1200", "Morning"}, {"2027-01-12", "3", "1200", "Noon"}} {
		if _, err := a.CardReply(context.Background(), "s", CardAnswer{Card: "c1", Values: bad}, false); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	reply(t, a, CardAnswer{Card: "c1", Values: []string{"2027-02-01", "4", "1500", "Evening"}}, false)
	sent := script.calls[1]
	if got := unstamped(sent[len(sent)-1]); !strings.Contains(got, "- When: 2027-02-01\n- Rooms: 4\n- Budget: 1500 £\n- Time: Evening") {
		t.Fatal(got)
	}
}

func TestCardStateFollowsTheChat(t *testing.T) {
	ask := func(id string) llm.Turn { return toolTurn(id, "show_card", backupCard) }
	ctx := context.Background()
	quiet := func(Event) {}

	t.Run("a typed message answers it", func(t *testing.T) {
		a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{ask("c1"), {Text: "ok"}}})
		_ = a.Run(ctx, "s", "p", quiet)
		_ = a.Run(ctx, "s", "never mind", quiet)
		if c := chatCards(t, a, "s")[0]; c.State != CardInChat || c.CanChange {
			t.Fatalf("%+v", c)
		}
		if _, err := a.CardReply(ctx, "s", CardAnswer{Card: "c1", Option: 1}, true); err == nil {
			t.Fatal("answered after the chat moved on")
		}
	})
	t.Run("an id used twice names one card", func(t *testing.T) {
		a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{ask("c1"), ask("c1")}})
		_ = a.Run(ctx, "s", "p", quiet)
		_ = a.Run(ctx, "s", "q", quiet)
		cards := chatCards(t, a, "s")
		if len(cards) != 2 || cards[0].ID == cards[1].ID || cards[0].State != CardInChat || cards[1].State != CardOpen {
			t.Fatalf("%+v %+v", cards[0], cards[1])
		}
	})
	t.Run("a summary ends the turn and waits for nothing", func(t *testing.T) {
		script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "show_card", `{"kind":"summary","title":"Buy the blue one","detail":"It lasts longer.","warning":"Prices change.","sections":[{"heading":"Why","text":"Reviews."}]}`)}}
		a, _ := setup(t, script)
		if err := a.Run(ctx, "s", "which one", quiet); err != nil {
			t.Fatal(err)
		}
		if c := chatCards(t, a, "s")[0]; c.State != "" || c.Warning != "Prices change." {
			t.Fatalf("%+v", c)
		}
	})
	t.Run("an approved command settles the answer", func(t *testing.T) {
		a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{ask("c1"), toolTurn("c2", "shell_exec", `{"command":"rm old.tar"}`), {Text: "Gone."}}})
		a.Config = config.NewHolder(&config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "ask"}})
		_ = a.Run(ctx, "s", "p", quiet)
		in, err := a.CardReply(ctx, "s", CardAnswer{Card: "c1", Option: 2}, false)
		if err != nil {
			t.Fatal(err)
		}
		h, _ := a.BeginTurn("s")
		asked := false
		if err := a.RunReply(ctx, h, in, func(e Event) {
			if e.Type == "approval_required" {
				asked = true
				a.Approvals.Reply(e.ToolCallID, true)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if c := chatCards(t, a, "s")[0]; !asked || c.CanChange {
			t.Fatalf("asked %v, %+v", asked, c)
		}
	})
}

// A tap must never pass for something the user said, however it reaches the
// approval classifier.
func TestTapsAreNotTheUsersWords(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "show_card", backupCard),
		toolTurn("c2", "shell_exec", `{"command":"rm old.tar"}`),
		{Text: `{"decision":"deny","reason":"no"}`},
		{Text: "Not allowed."},
	}}
	a, ws := setup(t, script)
	a.Config = config.NewHolder(&config.RuntimeConfig{Approvals: map[string]string{"shell_exec": "smart"}})
	if err := a.Run(context.Background(), "s", "look at my backups", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	reply(t, a, CardAnswer{Card: "c1", Option: 2}, false)
	if len(ws.ran) != 0 {
		t.Fatalf("ran %v", ws.ran)
	}
	var seen struct {
		Latest  string   `json:"latest_user_request"`
		Earlier []string `json:"earlier_user_requests"`
		Cards   []string `json:"card_answers"`
	}
	if err := json.Unmarshal([]byte(messageText(script.calls[2][1])), &seen); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(seen.Latest, "look at my backups") || len(seen.Earlier) != 0 {
		t.Fatalf("user requests: %+v", seen)
	}
	if len(seen.Cards) != 1 || !strings.Contains(seen.Cards[0], "Delete the old ones") {
		t.Fatalf("card answers: %+v", seen.Cards)
	}

	// What the user types on a card is theirs.
	script.turns = []llm.Turn{toolTurn("c3", "show_card", backupCard), {Text: "ok"}}
	if err := a.Run(context.Background(), "s", "ask again", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	reply(t, a, CardAnswer{Card: "c3", Text: "only last year's"}, false)
	last := script.calls[len(script.calls)-1]
	if got := recentUserRequest(last); !strings.HasSuffix(got, "only last year's") {
		t.Fatalf("typed answer: %q", got)
	}
}

// Compaction can cut just after a tap. The request before it must come back too.
func TestCompactionKeepsTheRequestBehindATap(t *testing.T) {
	ctx := context.Background()
	a, _ := setup(t, &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "show_card", backupCard), {Text: "one"}}})
	if err := a.Run(ctx, "s", "look at my backups", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	reply(t, a, CardAnswer{Card: "c1", Option: 1}, false)
	rows, _ := a.Store.Messages(ctx, "s", 0)
	if err := a.Store.SetCompaction(ctx, "s", "sum", rows[len(rows)-2].ID); err != nil {
		t.Fatal(err)
	}
	sess, _ := a.Store.GetSession(ctx, "s")
	hist, err := a.load(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	if got := recentUserRequest(hist.msgs); !strings.HasSuffix(got, "look at my backups") || len(recentCardAnswers(hist.msgs)) != 1 {
		t.Fatalf("%q from %d messages", got, len(hist.msgs))
	}
}

func TestGoalQuestionCard(t *testing.T) {
	ctx := context.Background()
	ask := toolTurn("c1", "show_card", backupCard)
	record := toolTurn("c2", "goal_progress", `{"note":"n","state":"needs_user","question":"Which backups should go?","open_steps":[{"step":1,"waiting_on":"user","why":"your choice"}]}`)
	for name, turns := range map[string][]llm.Turn{
		"card first":     {ask, record, {Text: "Over to you."}},
		"question first": {record, ask, {Text: "Over to you."}},
		"never recorded": {ask, {Text: "Over to you."}, record},
	} {
		t.Run(name, func(t *testing.T) {
			script := &scriptedLLM{turns: turns}
			a, _ := setup(t, script)
			saveGoal(t, a, store.Goal{ID: "g", Title: "T", Objective: "O", SessionID: "s", Schedule: "0 9 1 * *", Plan: []store.GoalStep{{Text: "one"}}})
			if err := a.RunUnattended(ctx, "s", "check in", 0, func(Event) {}); err != nil {
				t.Fatal(err)
			}
			card := func() (store.Goal, *CardView) {
				g, _ := a.Store.GetGoal(ctx, "g")
				rows, _ := a.Store.Messages(ctx, "s", 0)
				return g, GoalCard(g, rows)
			}
			if g, c := card(); g.State != store.StateNeedsUser || c == nil || c.State != CardOpen {
				t.Fatalf("%+v %+v", g, c)
			}

			script.turns = []llm.Turn{toolTurn("c4", "goal_progress", `{"note":"n","state":"continue"}`), {Text: "Thanks."}}
			reply(t, a, CardAnswer{Card: "c1", Option: 1}, false)
			if g, c := card(); g.Question != "" || g.CardID != "" || c != nil || g.ResumeAt == nil {
				t.Fatalf("after the answer: %+v %+v", g, c)
			}

			// A later question that is only text has no card.
			script.turns = []llm.Turn{toolTurn("c5", "goal_progress", `{"note":"n","state":"needs_user","question":"What is it for?","open_steps":[{"step":1,"waiting_on":"user","why":"your answer"}]}`), {Text: "?"}}
			if err := a.RunUnattended(ctx, "s", "check in", 0, func(Event) {}); err != nil {
				t.Fatal(err)
			}
			if g, c := card(); g.Question != "What is it for?" || c != nil {
				t.Fatalf("a text question: %+v %+v", g, c)
			}
		})
	}
}

func TestGoalCardHoldsNoPrivateFigures(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{})
	saveGoal(t, a, store.Goal{ID: "g", Title: "T", Objective: "O", SessionID: "s", PrivateDetails: "Weighs 90 kg"})
	form := `{"kind":"form","title":"Update","fields":[{"label":"Weight","type":"number","value":90,"min":40,"max":200,"unit":"kg"}]}`
	if out := goalCall(a, "s", "show_card", form); !strings.Contains(out, "private_details") {
		t.Fatal(out)
	}
}

func TestScheduledRunsHaveNoCards(t *testing.T) {
	l := &toolRecorder{}
	a, _ := setup(t, l)
	ctx := context.Background()
	has := func() bool { return strings.Contains(l.tools, "show_card") }
	_ = a.Run(ctx, "s", "p", func(Event) {})
	if !has() {
		t.Fatal("a chat has no show_card")
	}
	_ = a.RunUnattended(ctx, "s", "p", 0, func(Event) {})
	if has() {
		t.Fatal("a scheduled job has show_card")
	}
	saveGoal(t, a, store.Goal{ID: "g", Title: "T", Objective: "O", SessionID: "s"})
	_ = a.RunUnattended(ctx, "s", "p", 1, func(Event) {})
	if !has() {
		t.Fatal("a goal check-in has no show_card")
	}
}

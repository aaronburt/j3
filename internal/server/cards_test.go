package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func TestWSCardAnswer(t *testing.T) {
	l := &approvalLLM{turns: []llm.Turn{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "show_card", Arguments: `{"kind":"question","title":"Tea or coffee?","options":[{"label":"Tea"},{"label":"Coffee"}]}`}}},
		{Text: "Tea it is."},
	}}
	ts, ag := approvalServer(t, l)
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ag.Store.CreateGoal(ctx, store.Goal{ID: "g", Title: "T", Objective: "O", Status: store.GoalPaused, SessionID: id}); err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	write := func(m clientMessage) {
		t.Helper()
		if err := wsjson.Write(ctx, conn, m); err != nil {
			t.Fatal(err)
		}
	}
	write(clientMessage{Type: "prompt_send", SessionID: id, Prompt: "a drink"})
	if e := readUntil(t, ctx, conn, "tool_output"); e.Card == nil || e.Card.ID != "c1" || e.Card.State != agent.CardOpen || len(e.Card.Options) != 2 {
		t.Fatalf("%+v", e)
	}
	readUntil(t, ctx, conn, "turn_done")

	// The goal shows the card with its question.
	if _, err := ag.Store.MutateGoal(ctx, "g", func(g *store.Goal) (string, error) {
		g.Status, g.Question, g.CardID = store.GoalActive, "Tea or coffee?", "c1"
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	var goals []goalJSON
	getJSON(t, client, ts.URL+"/api/goals", &goals)
	if len(goals) != 1 || goals[0].Card == nil || goals[0].Card.Title != "Tea or coffee?" {
		t.Fatalf("%+v", goals)
	}

	write(clientMessage{Type: "card_answer", SessionID: id, Answer: agent.CardAnswer{Card: "c1", Option: 9}})
	if e := readUntil(t, ctx, conn, "error"); !strings.Contains(e.Text, "options") {
		t.Fatalf("%+v", e)
	}
	readUntil(t, ctx, conn, "turn_done")

	write(clientMessage{Type: "card_answer", SessionID: id, Answer: agent.CardAnswer{Card: "c1", Option: 1}})
	if e := readUntil(t, ctx, conn, "user_message"); e.CardAnswer == nil || e.CardAnswer.Option != 1 {
		t.Fatalf("%+v", e)
	}
	readUntil(t, ctx, conn, "turn_done")

	var rows []messageJSON
	getJSON(t, client, ts.URL+"/api/sessions/"+id+"/messages", &rows)
	var card *agent.CardView
	var answered bool
	for _, r := range rows {
		if r.Card != nil {
			card = r.Card
		}
		answered = answered || (r.Role == "user" && r.CardAnswer != nil && r.CardAnswer.Card == "c1")
	}
	if card == nil || card.State != agent.CardAnswered || card.Answer.Option != 1 || !card.CanChange || !answered {
		t.Fatalf("card %+v, answer row %v", card, answered)
	}
}

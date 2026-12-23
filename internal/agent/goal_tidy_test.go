package agent

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func TestTidyGoalsMovesInstructionsAndPersonalDetailsOffScreen(t *testing.T) {
	ctx := context.Background()
	model := &scriptedLLM{}
	a, _ := setup(t, model)
	st := a.Store
	long := "Get Sam Example from 90kg to 80kg. Check the food log every week and suggest one change."
	if err := st.CreateSession(ctx, store.Session{ID: "gs", Title: "Goal: Sam from 90kg to 80kg", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	saveGoal(t, a, store.Goal{ID: "g", Title: "Sam from 90kg to 80kg", Objective: long, SessionID: "gs",
		Plan: []store.GoalStep{{Text: "Weigh in at 90kg", Done: true}}})
	if _, err := st.MutateGoal(ctx, "g", func(g *store.Goal) (string, error) {
		g.NeedsTidy = true
		return "Sam is 89kg.", nil
	}); err != nil {
		t.Fatal(err)
	}
	notes, _ := st.GoalNotes(ctx, "g", 1)
	reply := func(title string) llm.Turn {
		return llm.Turn{Text: "```json\n" + `{"title":"` + title + `","summary":"Lose weight steadily.","plan":["Weigh in"],"question":"","notes":[{"id":` +
			strconv.FormatInt(notes[0].ID, 10) + `,"text":"Weight is down a little."}],"private_details":"Sam Example, 90kg now, target 80kg, 89kg last check"}` + "\n```"}
	}

	// A rewrite that still shows a private figure is refused.
	model.turns = []llm.Turn{reply("Reach 80kg")}
	if err := a.TidyGoals(ctx); err == nil || !strings.Contains(err.Error(), "80kg") {
		t.Fatalf("leak accepted: %v", err)
	}
	g, _ := st.GetGoal(ctx, "g")
	if !g.NeedsTidy || g.Objective != long {
		t.Fatalf("changed by a refused rewrite: %+v", g)
	}

	model.turns = []llm.Turn{reply("Lose weight")}
	if err := a.TidyGoals(ctx); err != nil {
		t.Fatal(err)
	}
	g, _ = st.GetGoal(ctx, "g")
	if g.NeedsTidy || g.Title != "Lose weight" || g.Objective != "Lose weight steadily." || g.Instructions != long ||
		!strings.Contains(g.PrivateDetails, "80kg") || g.Plan[0].Text != "Weigh in" || !g.Plan[0].Done {
		t.Fatalf("goal: %+v", g)
	}
	if notes, _ = st.GoalNotes(ctx, "g", 1); notes[0].Note != "Weight is down a little." {
		t.Fatalf("note: %q", notes[0].Note)
	}
	if sess, _ := st.GetSession(ctx, "gs"); sess.Title != "Goal: Lose weight" {
		t.Fatalf("chat title: %q", sess.Title)
	}
	// Check-ins keep what they need, and a tidied goal is left alone.
	system := a.goalContext(ctx, "gs")
	for _, want := range []string{"<goal_instructions>\n" + long, "90kg now"} {
		if !strings.Contains(system, want) {
			t.Fatalf("check-in context lacks %q:\n%s", want, system)
		}
	}
	if prompt := GoalCheckinPrompt(g); strings.Contains(prompt, "kg") {
		t.Fatalf("check-in turn shows figures: %s", prompt)
	}
	calls := len(model.calls)
	if err := a.TidyGoals(ctx); err != nil || len(model.calls) != calls {
		t.Fatalf("tidied twice: %v", err)
	}
}

func TestGoalCreateWantsAShortObjective(t *testing.T) {
	a, _ := setup(t, &scriptedLLM{})
	st := a.Store
	long := strings.Repeat("word ", 60)
	if out := goalCall(a, "s", "goal_create", `{"title":"Run","objective":"`+long+`"}`); !strings.Contains(out, "instructions") {
		t.Fatalf("long objective saved: %s", out)
	}
	if out := goalCall(a, "s", "goal_create", `{"title":"Run","objective":"Run 10k.","instructions":"`+long+`"}`); !strings.HasPrefix(out, "saved goal") {
		t.Fatalf("create: %s", out)
	}
	goals, _ := st.ListGoals(context.Background())
	if len(goals) != 1 || goals[0].Instructions != strings.TrimSpace(long) || goals[0].NeedsTidy {
		t.Fatalf("goals: %+v", goals)
	}
}

func TestPrivateLeakKnowsStonesAndFeet(t *testing.T) {
	private := "15st 4lb, 5ft 10, target 12.5 stone, checked on the 1st"
	for _, shown := range []string{"From 15 st down", "5ft tall", "Reach 12.5 stone"} {
		if privateLeak(private, shown) == nil {
			t.Errorf("%q allowed", shown)
		}
	}
	for _, shown := range []string{"Report on the 1st", "Compare 3 units", "Reach 16st"} {
		if err := privateLeak(private, shown); err != nil {
			t.Errorf("%q refused: %v", shown, err)
		}
	}
}

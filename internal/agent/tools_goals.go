package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/store"
)

// goalPrivacy keeps personal details out of the text a goal puts on screen.
// What the work needs goes in private_details, which no screen shows.
const goalPrivacy = "Goals are shown on screen, so their title, objective, plan, notes, summaries and questions must hold no personal information: no names, addresses, contact details, body measurements such as weight, injuries or medical conditions, or money or family details. Say \"you\" or leave it out (\"Lose weight\" without the figures, \"low-impact exercise\" without the injury); a country or other broad place is fine where the work needs it. Put personal details the work needs in private_details instead."

var bodyMeasure = regexp.MustCompile(`(?i)\b\d+(?:\.\d+)?\s*(?:kg|kgs|lb|lbs|stone|cm|ft|feet)\b|\b(?:\d*[02-9]|\d*11)(?:\.\d+)?\s*st\b`)

// privateLeak refuses goal text that repeats a weight or height the model
// itself filed as private, which it does even when told not to.
func privateLeak(private string, shown ...string) error {
	normal := func(s string) []string {
		found := bodyMeasure.FindAllString(s, -1)
		for i, f := range found {
			found[i] = strings.ToLower(strings.Join(strings.Fields(f), ""))
		}
		return found
	}
	kept := normal(private)
	for _, text := range shown {
		for _, m := range normal(text) {
			if slices.Contains(kept, m) {
				return fmt.Errorf("not saved: %q is in private_details, so leave it out of the text shown on screen and try again", m)
			}
		}
	}
	return nil
}

func init() {
	instructionsDesc := "Anything longer the check-ins need: how to do the work, constraints and how to tell it is done. Not shown on the goal's card. No personal details; those go in private_details."
	privateDesc := "Personal details the check-ins need, such as a current and target weight. Never shown on screen. Replaces what is kept, so include everything still needed."
	deadlineDesc := "The day the user wants this reached by, as YYYY-MM-DD, taken from what they said: \"before summer\" is the last day of May. \"none\" only if they said that it has no end date."
	stringList := func(desc string) map[string]any {
		return map[string]any{"type": "array", "description": desc, "items": map[string]any{"type": "string"}}
	}
	scheduleDesc := "5-field cron expression for check-ins, e.g. \"0 9 * * 1\". Hours are in the user's time zone when your instructions name one, else UTC; prefix CRON_TZ=<IANA zone> only if the user asks for another zone. Empty for manual check-ins only."
	toolTable["goal_list"] = tool{
		def: def("goal_list", "List the user's saved goals with their plans and latest progress.", nil),
		run: goalList,
	}
	toolTable["goal_create"] = tool{
		def: def("goal_create", "Save a long-term goal the user wants tracked over time, with a plan and scheduled check-ins that run in the goal's own chat. Use only when the user asks to save or track a goal, not for a task you can finish now. "+goalPrivacy, []string{"title", "objective", "deadline"},
			schemas.KV("title", str("Short name, up to 80 characters")),
			schemas.KV("objective", str("One short sentence, up to 200 characters, saying what the user wants to achieve. It is all the goal's card shows, with no personal details or figures such as weights; everything else goes in instructions or private_details.")),
			schemas.KV("instructions", str(instructionsDesc)),
			schemas.KV("deadline", str(deadlineDesc+" If they gave no date and none follows from it, ask them before you save the goal.")),
			schemas.KV("deadline_why", str("With a date: a few words on where it comes from, up to 80 characters, such as \"before summer\". Shown on the goal.")),
			schemas.KV("plan", stringList("Ordered plan steps")),
			schemas.KV("private_details", str(privateDesc)),
			schemas.KV("schedule", str(scheduleDesc))),
		run: goalCreate,
	}
	toolTable["goal_update"] = tool{
		def: def("goal_update", "Change a saved goal's title, objective, deadline, instructions, plan, schedule or status. Only the fields given are changed. "+goalPrivacy, []string{"goal_id"},
			schemas.KV("goal_id", str("Goal id from goal_list")),
			schemas.KV("title", str("New title")),
			schemas.KV("objective", str("New objective: one short sentence, up to 200 characters, shown on the goal's card")),
			schemas.KV("instructions", str("Replacement instructions. "+instructionsDesc)),
			schemas.KV("deadline", str(deadlineDesc)),
			schemas.KV("deadline_why", str("With a date: a few words on where it comes from, up to 80 characters, such as \"before summer\". Shown on the goal.")),
			schemas.KV("plan", stringList("Replacement plan; steps with unchanged text stay done")),
			schemas.KV("private_details", str(privateDesc)),
			schemas.KV("schedule", str(scheduleDesc)),
			schemas.KV("status", str("active, paused or done"))),
		run: goalUpdate,
	}
	toolTable["goal_progress"] = tool{
		def: def("goal_progress", "Record progress on the saved goal that this chat tracks. "+goalPrivacy, []string{"note"},
			schemas.KV("note", str("What was done or learned since the last entry, in one to three sentences; put long material in the chat or a workspace file")),
			schemas.KV("completed_steps", map[string]any{"type": "array", "description": "The plan steps now finished, each with its proof; this ticks them off",
				"items": map[string]any{"type": "object", "required": []string{"step", "proof"}, "properties": map[string]any{
					"step":  map[string]any{"type": "integer", "description": "The step's number"},
					"proof": str("What shows that it is finished, up to 300 characters: the result itself, such as the prices, links or test output you found, not that you did it"),
				}}}),
			schemas.KV("split_step", map[string]any{"type": "object", "required": []string{"step", "at"}, "description": "Cuts an open step in two where it joins work with \"and\", \"then\" or a comma, so that the finished part can be ticked while the rest waits. The words stay the same. Give it with only a note; the answer has the new step numbers.",
				"properties": map[string]any{
					"step": map[string]any{"type": "integer", "description": "The step's number"},
					"at":   str("The first words of the second part, exactly as in the step: \"track prices\" cuts \"Shortlist 3 models and track prices until April\""),
				}}),
			schemas.KV("reopened_steps", map[string]any{"type": "array", "description": "Numbers of ticked steps that turn out not to be finished", "items": map[string]any{"type": "integer"}}),
			schemas.KV("summary", str("With state, at the end of a check-in: a short summary, up to 1500 characters, of what you did and found, what you now understand about the goal and what comes next. The user can open it and you read it at the next check-in.")),
			schemas.KV("answer", map[string]any{"type": "object", "required": []string{"headline"}, "description": "Your best answer or result so far, whenever it changes. The goal's page shows it first. It replaces the one there.",
				"properties": map[string]any{
					"headline": str("The answer in one line, up to 120 characters, such as \"Get the MeacoFan 1056, but wait for the January sales\""),
					"detail":   str("What it rests on, in one to three plain sentences, up to 500 characters. No markdown."),
				}}),
			schemas.KV("deadline", str(deadlineDesc+" Accepted only while the goal has none, and never a date of your own choosing: if the user has not given one, ask.")),
			schemas.KV("deadline_quote", str("With deadline: the user's own words that give it, copied exactly from the goal's title, objective or instructions, or from a message of theirs in this chat")),
			schemas.KV("deadline_why", str("With a date: a few words on where it comes from, up to 80 characters, such as \"before summer\". Shown on the goal.")),
			schemas.KV("plan", stringList("Initial plan; accepted only while the goal has none")),
			schemas.KV("private_details", str(privateDesc)),
			schemas.KV("state", map[string]any{"type": "string", "enum": []string{store.StateContinue, store.StateNeedsUser, store.StateWaiting, store.GoalDone},
				"description": "How this check-in ends; give it in your last call. continue: more can be done now, so wake again shortly. needs_user: no progress is possible until the user answers the question. waiting: something else blocks the open steps. done: the whole goal is achieved; stops check-ins."}),
			schemas.KV("question", str("With needs_user: what the user must answer or do")),
			schemas.KV("open_steps", map[string]any{"type": "array", "description": "With needs_user and waiting: every plan step still open, and what holds it up. A step that nothing holds up is to be done now instead.",
				"items": map[string]any{"type": "object", "required": []string{"step", "waiting_on", "why"}, "properties": map[string]any{
					"step":       map[string]any{"type": "integer", "description": "The step's number"},
					"waiting_on": map[string]any{"type": "string", "enum": []string{waitingOnUser, waitingOnDate, waitingOnOther}, "description": "user: something the user must answer or do. date: a time that has not come. other: anything else, such as an earlier open step."},
					"why":        str("What exactly it waits for, in a few words the user can read, such as \"the January sales\""),
				}}}),
			schemas.KV("wait_hours", map[string]any{"type": "number", "description": "With waiting, and with needs_user when something can go on without the answer: how long until looking again is worth it. 0.5 is 30 minutes, 24 a day, 168 a week. May be left out only when a scheduled check-in comes within a week."})),
		run: goalProgress,
	}
	toolOrder = append(toolOrder, "goal_list", "goal_create", "goal_update", "goal_progress")
}

// shortObjective refuses an objective the assistant wrote that is too long for
// the goal's card.
func shortObjective(objective string) error {
	if utf8.RuneCountInString(strings.TrimSpace(objective)) > maxGoalSummary {
		return fmt.Errorf("not saved: the objective is shown on the goal's card, so make it one short sentence of at most %d characters and put the rest in instructions", maxGoalSummary)
	}
	return nil
}

func planSteps(texts []string) []store.GoalStep {
	out := make([]store.GoalStep, len(texts))
	for i, t := range texts {
		out[i] = store.GoalStep{Text: t}
	}
	return out
}

// ReplacePlan returns the new plan, keeping the done mark of any step whose
// text is unchanged.
func ReplacePlan(old []store.GoalStep, texts []string) []store.GoalStep {
	done := map[string]store.GoalStep{}
	for _, st := range old {
		if st.Done {
			done[st.Text] = st
		}
	}
	out := planSteps(texts)
	for i := range out {
		if st, ok := done[strings.Join(strings.Fields(out[i].Text), " ")]; ok {
			out[i] = st
		}
	}
	return out
}

func describeNext(g store.Goal, zone string) string {
	if g.NextCheckAt == nil {
		return "no scheduled check-ins"
	}
	return "next check-in " + inZone(*g.NextCheckAt, zone).Format("Mon 2006-01-02 15:04 MST")
}

func goalList(ctx context.Context, a *Agent, _ json.RawMessage, _ string) (string, error) {
	goals, err := a.Store.ListGoals(ctx)
	if err != nil {
		return "", err
	}
	if len(goals) == 0 {
		return "no saved goals", nil
	}
	var b strings.Builder
	for _, g := range goals {
		notes, err := a.Store.GoalNotes(ctx, g.ID, 3)
		if err != nil {
			return "", err
		}
		record := goalRecord(g, notes, a.userZone(ctx))
		if g.Instructions != "" {
			record += "\nInstructions: " + g.Instructions
		}
		record = goalRecordClose.ReplaceAllString(record, `<\/goal_record>`)
		fmt.Fprintf(&b, "<goal_record id=%q>\n%s\n</goal_record>\n", g.ID, record)
	}
	return Truncate(b.String()), nil
}

func goalCreate(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var in struct {
		Title        string   `json:"title"`
		Objective    string   `json:"objective"`
		Instructions string   `json:"instructions"`
		Plan         []string `json:"plan"`
		Schedule     string   `json:"schedule"`
		Private      string   `json:"private_details"`
		Deadline     string   `json:"deadline"`
		DeadlineWhy  string   `json:"deadline_why"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	if err := shortObjective(in.Objective); err != nil {
		return "", err
	}
	if err := privateLeak(in.Private, append([]string{in.Title, in.Objective, in.Instructions, in.DeadlineWhy}, in.Plan...)...); err != nil {
		return "", err
	}
	parent, err := a.Store.GetSession(ctx, sessionIDFromContext(ctx))
	if err != nil {
		return "", err
	}
	zone := a.userZone(ctx)
	g := store.Goal{ID: newSubagentID(), Title: in.Title, Objective: in.Objective, Plan: planSteps(in.Plan), Schedule: ZonedSchedule(in.Schedule, zone), Status: store.GoalActive, PrivateDetails: in.Private, Instructions: in.Instructions}
	if err := setDeadline(&g, in.Deadline, in.DeadlineWhy, zone); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if err := NormalizeGoal(&g, now); err != nil {
		return "", err
	}
	ReviveGoal(store.Goal{}, &g, now)
	if g.SessionID, err = NewGoalSession(ctx, a.Store, g.Title, parent.Provider, parent.Model); err != nil {
		return "", err
	}
	if err := a.Store.CreateGoal(ctx, g); err != nil {
		return "", err
	}
	next := describeNext(g, zone)
	if g.ContinuesAt() != nil {
		next = "work on it starts now, " + next
		a.wakeGoal(g.ID)
	}
	out := fmt.Sprintf("saved goal %s (%s); check-ins run in the chat %q and it is listed on the Goals page", g.ID, next, goalSessionPrefix+g.Title)
	if g.Deadline == "" {
		out += ". It has no deadline yet: the first check-in asks the user for one unless it can tell"
	}
	return out, nil
}

func goalUpdate(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var in struct {
		GoalID       string    `json:"goal_id"`
		Title        *string   `json:"title"`
		Objective    *string   `json:"objective"`
		Instructions *string   `json:"instructions"`
		Plan         *[]string `json:"plan"`
		Schedule     *string   `json:"schedule"`
		Status       *string   `json:"status"`
		Private      *string   `json:"private_details"`
		Deadline     *string   `json:"deadline"`
		DeadlineWhy  *string   `json:"deadline_why"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	if in.Objective != nil {
		if err := shortObjective(*in.Objective); err != nil {
			return "", err
		}
	}
	zone, revived := a.userZone(ctx), false
	g, err := a.Store.MutateGoal(ctx, in.GoalID, func(g *store.Goal) (string, error) {
		before, now := *g, time.Now().UTC()
		if in.Title != nil {
			g.Title = *in.Title
		}
		if in.Objective != nil {
			g.Objective = *in.Objective
		}
		if in.Instructions != nil {
			g.Instructions = *in.Instructions
		}
		// Text written now needs no later tidying.
		if in.Title != nil || in.Objective != nil {
			g.NeedsTidy = false
		}
		if in.Plan != nil {
			g.Plan = ReplacePlan(g.Plan, *in.Plan)
		}
		// Repeating the current schedule must not move it to another zone.
		if in.Schedule != nil && strings.TrimSpace(*in.Schedule) != g.Schedule {
			g.Schedule = ZonedSchedule(*in.Schedule, zone)
		}
		if in.Status != nil {
			g.Status = *in.Status
		}
		// Repeating the deadline is no change, also once it has passed.
		if in.Deadline != nil && strings.TrimSpace(*in.Deadline) != g.Deadline {
			why := ""
			if in.DeadlineWhy != nil {
				why = *in.DeadlineWhy
			}
			if err := setDeadline(g, *in.Deadline, why, zone); err != nil {
				return "", err
			}
		}
		if in.Private != nil {
			g.PrivateDetails = *in.Private
		}
		// Only what this call writes is checked: the user may have typed figures
		// into the goal themselves.
		var written []string
		for _, s := range []*string{in.Title, in.Objective, in.Instructions, in.DeadlineWhy} {
			if s != nil {
				written = append(written, *s)
			}
		}
		if in.Plan != nil {
			written = append(written, *in.Plan...)
		}
		if err := privateLeak(g.PrivateDetails, written...); err != nil {
			return "", err
		}
		if err := NormalizeGoal(g, now); err != nil {
			return "", err
		}
		revived = ReviveGoal(before, g, now)
		return "", nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", errors.New("no goal with that id")
	}
	if err != nil {
		return "", err
	}
	if revived {
		a.wakeGoal(g.ID)
	}
	return fmt.Sprintf("updated goal %s: %s, %s", g.ID, g.Status, describeNext(g, zone)), nil
}

// goalState is the state a goal_progress call gives. A question means that the
// goal needs the user, also where the model called that waiting: the question
// would otherwise be dropped and never reach them.
func goalState(state, question string) string {
	if question != "" && (state == "" || state == store.StateWaiting) {
		return store.StateNeedsUser
	}
	return state
}

func goalProgress(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var in struct {
		Note           string         `json:"note"`
		Summary        string         `json:"summary"`
		CompletedSteps []finishedStep `json:"completed_steps"`
		ReopenedSteps  []int          `json:"reopened_steps"`
		Plan           []string       `json:"plan"`
		Question       string         `json:"question"`
		WaitHours      float64        `json:"wait_hours"`
		State          string         `json:"state"`
		Private        *string        `json:"private_details"`
		OpenSteps      []heldUp       `json:"open_steps"`
		Deadline       string         `json:"deadline"`
		DeadlineWhy    string         `json:"deadline_why"`
		DeadlineQuote  string         `json:"deadline_quote"`
		Answer         *struct {
			Headline string `json:"headline"`
			Detail   string `json:"detail"`
		} `json:"answer"`
		SplitStep *struct {
			Step int    `json:"step"`
			At   string `json:"at"`
		} `json:"split_step"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	note := strings.TrimSpace(in.Note)
	if note == "" || utf8.RuneCountInString(note) > maxGoalNoteRunes {
		return "", fmt.Errorf("note must be between 1 and %d characters", maxGoalNoteRunes)
	}
	summary := clipText(strings.TrimSpace(in.Summary), maxCheckinSummary)
	question := clipText(strings.TrimSpace(in.Question), maxGoalQuestion)
	in.State = goalState(in.State, question)
	if in.SplitStep != nil && (in.State != "" || len(in.Plan)+len(in.CompletedSteps)+len(in.ReopenedSteps)+len(in.OpenSteps) > 0) {
		return "", errors.New("not recorded: split_step changes the step numbers, so give it with only a note, then record the rest in another call")
	}
	if in.State == store.StateContinue && question != "" {
		return "", errors.New("not recorded: do what does not depend on the answer first, then ask with needs_user; with continue, leave the question out")
	}
	switch in.State {
	case "", store.StateContinue, store.StateWaiting, store.GoalDone:
	case store.StateNeedsUser:
		if question == "" {
			return "", errors.New("not recorded: needs_user needs a question for the user")
		}
	default:
		return "", errors.New("state must be continue, needs_user, waiting or done")
	}
	// Only the goal tracked by this chat can be written without approval.
	bound, err := a.Store.GoalBySession(ctx, sessionIDFromContext(ctx))
	if errors.Is(err, store.ErrNotFound) {
		return "", errors.New("this chat does not track a saved goal; use goal_update to change one")
	}
	if err != nil {
		return "", err
	}
	card, zone, quoted := "", a.userZone(ctx), false
	if in.State == store.StateNeedsUser || in.Deadline != "" {
		rows, err := a.Store.Messages(ctx, bound.SessionID, 0)
		if err != nil {
			return "", err
		}
		if in.State == store.StateNeedsUser {
			card = openQuestionCard(rows)
		}
		quoted = userSaid(in.DeadlineQuote, bound, rows)
	}
	g, err := a.Store.RecordGoal(ctx, bound.ID, func(g *store.Goal) (store.GoalNote, error) {
		entry := store.GoalNote{Note: note, Summary: summary}
		if g.LastCheckStatus == store.CheckRunning {
			entry.CheckinAt = g.LastCheckAt
		}
		if entry.CheckinAt != nil && in.State != "" && summary == "" {
			return entry, errors.New("not recorded: a check-in ends with a summary, so give one with the state")
		}
		if len(in.Plan) > 0 {
			if len(g.Plan) > 0 {
				return entry, errors.New("the goal already has a plan; changing it needs goal_update, which the user approves")
			}
			g.Plan = planSteps(in.Plan)
		}
		if in.SplitStep != nil {
			if err := splitStep(g, in.SplitStep.Step, in.SplitStep.At); err != nil {
				return entry, err
			}
		}
		if d := strings.TrimSpace(in.Deadline); d != "" && d != g.Deadline {
			if g.Deadline != "" {
				return entry, errors.New("not recorded: the goal already has a deadline; changing it needs goal_update, which the user approves")
			}
			if !quoted {
				return entry, errors.New("not recorded: a deadline has to come from the user. Give their own words for it in deadline_quote, copied exactly from the goal's title, objective or instructions or from a message of theirs here. If they have not said, leave deadline out and ask them with needs_user")
			}
			if err := setDeadline(g, d, in.DeadlineWhy, zone); err != nil {
				return entry, err
			}
		}
		next := g.NextCheckAt
		// An empty string is more likely a filled-in blank than a request to forget.
		if in.Private != nil && strings.TrimSpace(*in.Private) != "" {
			g.PrivateDetails = *in.Private
		}
		shown := append([]string{note, summary, in.Question, in.DeadlineWhy}, in.Plan...)
		if in.Answer != nil {
			shown = append(shown, in.Answer.Headline, in.Answer.Detail)
		}
		for _, s := range in.CompletedSteps {
			shown = append(shown, s.Proof)
		}
		for _, h := range in.OpenSteps {
			shown = append(shown, h.Why)
		}
		if err := privateLeak(g.PrivateDetails, shown...); err != nil {
			return entry, err
		}
		now := time.Now().UTC()
		if in.Answer != nil {
			headline, detail := clipText(oneLine(in.Answer.Headline), maxGoalAnswer), clipText(strings.TrimSpace(in.Answer.Detail), maxGoalAnswerMore)
			if headline != "" && (headline != g.Answer || detail != g.AnswerDetail) {
				g.Answer, g.AnswerDetail, g.AnsweredAt = headline, detail, &now
			}
		}
		switch in.State {
		case "":
			// A note part way through leaves the state and any question alone.
		case store.GoalDone:
			g.Status = store.GoalDone
		default:
			g.State, g.Question, g.CardID, g.ResumeAt = in.State, "", card, nil
			if in.State == store.StateNeedsUser {
				g.Question = question
			}
			if in.State == store.StateContinue {
				g.ResumeAt = &now
			} else if in.WaitHours > 0 {
				at := now.Add(time.Duration(min(in.WaitHours, maxGoalWaitHours) * float64(time.Hour)))
				// A goal is not left asleep past its own deadline.
				if day, ok := deadlineDay(*g, zone); ok {
					if due := day.Add(deadlineHour * time.Hour).UTC(); due.After(now) && at.After(due) {
						at = due
					}
				}
				g.ResumeAt = &at
			}
		}
		if err := NormalizeGoal(g, now); err != nil {
			return entry, err
		}
		// Recording progress must not push back a check-in that is already due.
		if g.Status == store.GoalActive {
			g.NextCheckAt = next
		}
		// Numbers refer to the plan after blank steps are dropped.
		for _, n := range in.ReopenedSteps {
			if n < 1 || n > len(g.Plan) {
				return entry, fmt.Errorf("there is no plan step %d", n)
			}
			g.Plan[n-1].Done, g.Plan[n-1].Proof = false, ""
		}
		for _, s := range in.CompletedSteps {
			if s.Step < 1 || s.Step > len(g.Plan) {
				return entry, fmt.Errorf("there is no plan step %d", s.Step)
			}
			st := &g.Plan[s.Step-1]
			if st.Done {
				continue
			}
			proof := clipText(oneLine(s.Proof), maxGoalProof)
			if proof == "" {
				return entry, fmt.Errorf("not recorded: step %d is ticked off only with proof, so give completed_steps as [{\"step\":%d,\"proof\":\"what you found that shows it is finished\"}]", s.Step, s.Step)
			}
			*st = store.GoalStep{Text: st.Text, Done: true, Proof: proof}
			entry.Steps = append(entry.Steps, st.Text)
		}
		if open := openStepNumbers(g.Plan); entry.CheckinAt != nil && in.State == store.GoalDone && open != "" {
			return entry, fmt.Errorf("not recorded: the goal is not done while steps %s are open; tick off what is finished with completed_steps, or give another state", open)
		}
		if err := settleSteps(g, in.State, in.OpenSteps); err != nil {
			return entry, err
		}
		if in.State == store.StateWaiting && g.Deadline == "" {
			return entry, errors.New("not recorded: the goal has no deadline. Give one with deadline and deadline_quote if the user has said when; otherwise ask them for it: give needs_user with a question that offers likely dates and \"no deadline\", and wait_hours so that the work goes on meanwhile")
		}
		if in.State == store.StateWaiting && g.ResumeAt == nil && (g.NextCheckAt == nil || g.NextCheckAt.Sub(now) > maxSilentWait) {
			return entry, errors.New("not recorded: no check-in comes within a week, so say with wait_hours when to look again")
		}
		return entry, nil
	})
	if err != nil {
		return "", err
	}
	done := 0
	for _, st := range g.Plan {
		if st.Done {
			done++
		}
	}
	out := fmt.Sprintf("recorded; %d of %d steps done, goal %s", done, len(g.Plan), g.Status)
	if open := openStepNumbers(g.Plan); open != "" && g.Status == store.GoalActive {
		out += "; still open: " + open
	}
	if in.SplitStep != nil {
		out += ". The steps are now:"
		for i, st := range g.Plan {
			out += fmt.Sprintf("\n%d. %s", i+1, st.Text)
		}
	}
	return out, nil
}

// userSaid reports whether quote is in what the user approved as the goal or
// wrote in its chat. The plan does not count: the model drafts it on its own.
func userSaid(quote string, g store.Goal, rows []store.Message) bool {
	plain := func(s string) string { return strings.ToLower(oneLine(s)) }
	if quote = strings.Trim(plain(quote), " .\"'"); quote == "" {
		return false
	}
	said := []string{g.Title, g.Objective, g.Instructions, g.PrivateDetails}
	for _, m := range rows {
		if m.Role == "user" {
			said = append(said, m.Text)
		}
	}
	return slices.ContainsFunc(said, func(s string) bool { return strings.Contains(plain(s), quote) })
}

// finishedStep is a step the model ticks off.
type finishedStep struct {
	Step  int    `json:"step"`
	Proof string `json:"proof"`
}

// UnmarshalJSON also reads a bare step number, so that the refusal it leads to
// can say what is missing.
func (s *finishedStep) UnmarshalJSON(raw []byte) error {
	if json.Unmarshal(raw, &s.Step) == nil {
		return nil
	}
	type plain finishedStep
	return json.Unmarshal(raw, (*plain)(s))
}

// heldUp is the model's account of one step that it leaves open.
type heldUp struct {
	Step      int    `json:"step"`
	WaitingOn string `json:"waiting_on"`
	Why       string `json:"why"`
}

const (
	waitingOnUser  = "user"
	waitingOnDate  = "date"
	waitingOnOther = "other"

	maxGoalProof = 300
	maxHeldUpWhy = 200
	// maxSilentWait is the longest a goal waits for its schedule without having
	// said when to look again.
	maxSilentWait = 7 * 24 * time.Hour
)

// asksTheUser matches a plan step that is itself a question to the user.
var asksTheUser = regexp.MustCompile(`(?i)^(?:ask|confirm with|check with) (?:the user|user|you)\b`)

// stepJoint matches what joins two pieces of work at the end of the first.
var stepJoint = regexp.MustCompile(`(?i)(?:\s*[,;]\s*(?:(?:and|&)\s+)?(?:then\s+)?|\s+(?:and|&)\s+(?:then\s+)?|\s+then\s+)$`)

var stepJoinWord = regexp.MustCompile(`(?i)^(?:(?:and|&)\s+)?(?:then\s+)?`)

// splitStep cuts open step n in two just before the words at. The model may do
// this without approval because it adds nothing to the plan: both parts keep the
// step's own words, and only a joining word or comma between them is dropped.
func splitStep(g *store.Goal, n int, at string) error {
	if n < 1 || n > len(g.Plan) {
		return fmt.Errorf("there is no plan step %d", n)
	}
	step := g.Plan[n-1]
	if step.Done {
		return fmt.Errorf("not recorded: step %d is already ticked", n)
	}
	at = oneLine(at)
	i := strings.Index(step.Text, at)
	if at == "" || i < 0 || strings.Count(step.Text, at) > 1 {
		return fmt.Errorf("not recorded: \"at\" must be words that appear exactly once in step %d: %s", n, step.Text)
	}
	// The joining word may have been given as the start of the second part.
	i += len(stepJoinWord.FindString(at))
	first, second := step.Text[:i], step.Text[i:]
	if second == "" {
		return fmt.Errorf("not recorded: nothing follows \"%s\" in step %d", at, n)
	}
	joint := stepJoint.FindStringIndex(first)
	if joint == nil || joint[0] == 0 || strings.Count(first, "(") != strings.Count(first, ")") {
		return fmt.Errorf("not recorded: step %d can be cut only where \"and\", \"then\" or a comma joins two pieces of work", n)
	}
	r, size := utf8.DecodeRuneInString(second)
	g.Plan = slices.Replace(g.Plan, n-1, n,
		store.GoalStep{Text: first[:joint[0]]},
		store.GoalStep{Text: string(unicode.ToUpper(r)) + second[size:]})
	return nil
}

// settleSteps holds the model to its account of the open steps. A goal cannot
// stop to wait while a step needs the user, or while nothing is known to hold a
// step up, however sure the model is that there is nothing to do.
func settleSteps(g *store.Goal, state string, held []heldUp) error {
	if state == "" || state == store.GoalDone {
		return nil
	}
	open := openStepNumbers(g.Plan)
	if len(g.Plan) > 0 && open == "" && state != store.StateNeedsUser {
		return errors.New("not recorded: every step is ticked, so give done if the goal is achieved, or reopen a step that is not finished")
	}
	for i := range g.Plan {
		g.Plan[i].WaitingOn, g.Plan[i].Blocked = "", ""
	}
	if state == store.StateContinue || open == "" {
		return nil
	}
	for _, h := range held {
		if h.Step < 1 || h.Step > len(g.Plan) {
			return fmt.Errorf("there is no plan step %d", h.Step)
		}
		switch h.WaitingOn {
		case waitingOnUser, waitingOnDate, waitingOnOther:
		default:
			return errors.New("not recorded: waiting_on must be user, date or other")
		}
		if st := &g.Plan[h.Step-1]; !st.Done {
			st.WaitingOn, st.Blocked = h.WaitingOn, clipText(oneLine(h.Why), maxHeldUpWhy)
		}
	}
	var missing, onUser []string
	for i, st := range g.Plan {
		switch {
		case st.Done:
		case st.Blocked == "":
			missing = append(missing, strconv.Itoa(i+1))
		case st.WaitingOn == waitingOnUser || asksTheUser.MatchString(st.Text):
			onUser = append(onUser, strconv.Itoa(i+1))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not recorded: steps %s are open and unaccounted for. Tick each one off if its work is done, do it now if you can, or say in open_steps what holds it up", strings.Join(missing, ", "))
	}
	if state == store.StateWaiting && len(onUser) > 0 {
		return fmt.Errorf("not recorded: steps %s need the user, so this is not waiting. Tick a step off if they have already answered it; otherwise ask, with a closed question on a card where you can, and give needs_user with the question", strings.Join(onUser, ", "))
	}
	return nil
}

// openStepNumbers lists the unfinished steps, numbered as the model sees them.
func openStepNumbers(plan []store.GoalStep) string {
	var open []string
	for i, st := range plan {
		if !st.Done {
			open = append(open, strconv.Itoa(i+1))
		}
	}
	return strings.Join(open, ", ")
}

// goalPreview is what the approval card shows for a goal write.
// Times are shown in zone, and a schedule without one is shown as it will be
// saved. current is the goal's schedule now, which repeating does not change.
func goalPreview(arguments, zone, current string) (string, bool) {
	var in struct {
		Title        *string   `json:"title"`
		Objective    *string   `json:"objective"`
		Instructions *string   `json:"instructions"`
		Plan         *[]string `json:"plan"`
		Schedule     *string   `json:"schedule"`
		Status       *string   `json:"status"`
		Private      *string   `json:"private_details"`
		Deadline     *string   `json:"deadline"`
		DeadlineWhy  *string   `json:"deadline_why"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return "", false
	}
	var b strings.Builder
	line := func(label string, v *string) {
		if v != nil {
			fmt.Fprintf(&b, "%s: %s\n", label, *v)
		}
	}
	line("Title", in.Title)
	line("Objective", in.Objective)
	line("Deadline", in.Deadline)
	line("Why that date", in.DeadlineWhy)
	line("Instructions for check-ins", in.Instructions)
	if in.Plan != nil {
		b.WriteString("Plan:\n")
		for i, st := range *in.Plan {
			fmt.Fprintf(&b, "%d. %s\n", i+1, st)
		}
	}
	if in.Schedule != nil {
		schedule := strings.TrimSpace(*in.Schedule)
		if schedule != current {
			schedule = ZonedSchedule(schedule, zone)
		}
		if next, err := NextGoalCheck(schedule, time.Now()); err == nil && next != nil {
			fmt.Fprintf(&b, "Check-ins: %s (next %s)\n", schedule, inZone(*next, zone).Format("Mon 2006-01-02 15:04 MST"))
		} else {
			line("Check-ins", in.Schedule)
		}
	}
	line("Status", in.Status)
	line("Kept for check-ins, not shown on the goal", in.Private)
	return strings.TrimRight(b.String(), "\n"), true
}

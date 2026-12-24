package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

const (
	GoalActive = "active"
	GoalPaused = "paused"
	GoalDone   = "done"

	// How a check-in on an active goal ended.
	StateContinue  = "continue"   // more can be done; the heartbeat goes on
	StateNeedsUser = "needs_user" // nothing more until the user answers
	StateWaiting   = "waiting"    // blocked by something other than the user

	// CheckRunning is a goal's LastCheckStatus while a check-in is under way.
	CheckRunning = "running"

	// NoDeadline is the Deadline of a goal the user wants no end date for.
	NoDeadline = "none"

	// maxGoalNotes bounds a goal's progress log; the oldest entries are dropped.
	maxGoalNotes = 200
)

type GoalStep struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
	// Proof is what the model gave to show that the step is finished. It is
	// empty on a step the user ticked.
	Proof string `json:"proof,omitempty"`
	// WaitingOn and Blocked say who or what held up an open step when it was
	// last looked at, and why. Both are empty when nothing did.
	WaitingOn string `json:"waiting_on,omitempty"`
	Blocked   string `json:"blocked,omitempty"`
}

// Goal is a saved long-term aim that is checked on over time in its own chat.
type Goal struct {
	ID              string
	Title           string
	Objective       string
	Plan            []GoalStep
	Schedule        string // cron expression; empty means manual check-ins only
	Status          string
	Question        string // what the last check-in needs from the user
	SessionID       string
	NextCheckAt     *time.Time
	LastCheckAt     *time.Time
	LastCheckStatus string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	// PrivateDetails is for the assistant's check-ins only; no screen shows it.
	PrivateDetails string
	// Instructions is how check-ins should do the work. The goal's card does
	// not show it.
	Instructions string
	// NeedsTidy marks a goal saved before instructions were kept apart, whose
	// on-screen text has not been tidied yet.
	NeedsTidy bool
	// State is how the last check-in ended, or empty when it did not say.
	State string
	// ResumeAt is when the heartbeat may next carry on with the open steps. It
	// is nil when only the user or the schedule can move the goal on.
	ResumeAt *time.Time
	// CardID is the card in the goal's chat that asks Question, or "".
	CardID string
	// Deadline is the day the user wants the goal reached by (YYYY-MM-DD),
	// NoDeadline when they said it has none, or empty while nobody has said.
	Deadline string
	// DeadlineWhy says in a few words where the date comes from.
	DeadlineWhy string
	// Answer is the best answer so far in one line, AnswerDetail what it rests
	// on, and AnsweredAt when either last changed.
	Answer       string
	AnswerDetail string
	AnsweredAt   *time.Time
}

// OpenSteps reports whether the plan has work left, or is still to be drafted.
func (g Goal) OpenSteps() bool {
	return len(g.Plan) == 0 || slices.ContainsFunc(g.Plan, func(s GoalStep) bool { return !s.Done })
}

// ContinuesAt is when the heartbeat will carry on with the goal, or nil if it
// will not. A goal without a schedule is only worked on when the user asks.
func (g Goal) ContinuesAt() *time.Time {
	if g.Status != GoalActive || !g.OpenSteps() {
		return nil
	}
	return g.ResumeAt
}

// GoalNote is one entry in a goal's progress log.
type GoalNote struct {
	ID   int64
	Note string
	// Summary is what the check-in did and now understands. Only the entry that
	// ends a check-in has one.
	Summary string
	// Steps are the plan steps finished with this entry.
	Steps []string
	// CheckinAt is when the check-in that wrote the entry began, or nil when it
	// was written outside one.
	CheckinAt *time.Time
	CreatedAt time.Time
}

const goalCols = `id, title, objective, plan_json, schedule, status, question, session_id, next_check_at, last_check_at, last_check_status, created_at, updated_at, private_details, instructions, needs_tidy, state, resume_at, card_id, deadline, deadline_why, answer, answer_detail, answered_at`

func scanGoal(r scanner) (Goal, error) {
	var g Goal
	var plan string
	err := r.Scan(&g.ID, &g.Title, &g.Objective, &plan, &g.Schedule, &g.Status, &g.Question, &g.SessionID,
		&g.NextCheckAt, &g.LastCheckAt, &g.LastCheckStatus, &g.CreatedAt, &g.UpdatedAt, &g.PrivateDetails,
		&g.Instructions, &g.NeedsTidy, &g.State, &g.ResumeAt, &g.CardID,
		&g.Deadline, &g.DeadlineWhy, &g.Answer, &g.AnswerDetail, &g.AnsweredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Goal{}, ErrNotFound
	}
	if err != nil {
		return Goal{}, err
	}
	if err := json.Unmarshal([]byte(plan), &g.Plan); err != nil {
		return Goal{}, err
	}
	return g, nil
}

func planJSON(plan []GoalStep) (string, error) {
	if plan == nil {
		plan = []GoalStep{}
	}
	b, err := json.Marshal(plan)
	return string(b), err
}

func (s *Store) CreateGoal(ctx context.Context, g Goal) error {
	plan, err := planJSON(g.Plan)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO goals (id, title, objective, plan_json, schedule, status, session_id, next_check_at, private_details, instructions, resume_at, deadline, deadline_why) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.Title, g.Objective, plan, g.Schedule, g.Status, g.SessionID, g.NextCheckAt, g.PrivateDetails, g.Instructions, g.ResumeAt, g.Deadline, g.DeadlineWhy)
	return err
}

func (s *Store) GetGoal(ctx context.Context, id string) (Goal, error) {
	return scanGoal(s.db.QueryRowContext(ctx, `SELECT `+goalCols+` FROM goals WHERE id = ?`, id))
}

// GoalBySession returns the goal whose check-ins run in the session.
func (s *Store) GoalBySession(ctx context.Context, sessionID string) (Goal, error) {
	return scanGoal(s.db.QueryRowContext(ctx, `SELECT `+goalCols+` FROM goals WHERE session_id = ?`, sessionID))
}

func (s *Store) ListGoals(ctx context.Context) ([]Goal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+goalCols+` FROM goals ORDER BY status = 'done', created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Goal
	for rows.Next() {
		g, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// MutateGoal is RecordGoal with a plain note.
func (s *Store) MutateGoal(ctx context.Context, id string, change func(g *Goal) (note string, err error)) (Goal, error) {
	return s.RecordGoal(ctx, id, func(g *Goal) (GoalNote, error) {
		note, err := change(g)
		return GoalNote{Note: note}, err
	})
}

// RecordGoal applies change to the stored goal in one transaction and, when
// the entry it returns has a note, appends it to the progress log. An error
// from change leaves the goal untouched. change must not call the store.
func (s *Store) RecordGoal(ctx context.Context, id string, change func(g *Goal) (GoalNote, error)) (Goal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Goal{}, err
	}
	defer tx.Rollback()
	g, err := scanGoal(tx.QueryRowContext(ctx, `SELECT `+goalCols+` FROM goals WHERE id = ?`, id))
	if err != nil {
		return Goal{}, err
	}
	note, err := change(&g)
	if err != nil {
		return Goal{}, err
	}
	plan, err := planJSON(g.Plan)
	if err != nil {
		return Goal{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE goals SET title = ?, objective = ?, plan_json = ?, schedule = ?, status = ?, question = ?, session_id = ?,
		   next_check_at = ?, last_check_at = ?, last_check_status = ?, private_details = ?, instructions = ?, needs_tidy = ?, state = ?, resume_at = ?, card_id = ?,
		   deadline = ?, deadline_why = ?, answer = ?, answer_detail = ?, answered_at = ?,
		   updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		g.Title, g.Objective, plan, g.Schedule, g.Status, g.Question, g.SessionID,
		g.NextCheckAt, g.LastCheckAt, g.LastCheckStatus, g.PrivateDetails,
		g.Instructions, g.NeedsTidy, g.State, g.ResumeAt, g.CardID,
		g.Deadline, g.DeadlineWhy, g.Answer, g.AnswerDetail, g.AnsweredAt, id); err != nil {
		return Goal{}, err
	}
	if note.Note != "" {
		steps, err := json.Marshal(note.Steps)
		if err != nil {
			return Goal{}, err
		}
		if len(note.Steps) == 0 {
			steps = []byte("[]")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO goal_notes (goal_id, note, summary, steps_json, checkin_at) VALUES (?, ?, ?, ?, ?)`,
			id, note.Note, note.Summary, string(steps), note.CheckinAt); err != nil {
			return Goal{}, err
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM goal_notes WHERE goal_id = ? AND id NOT IN (SELECT id FROM goal_notes WHERE goal_id = ? ORDER BY id DESC LIMIT ?)`,
			id, id, maxGoalNotes); err != nil {
			return Goal{}, err
		}
	}
	return g, tx.Commit()
}

// GoalNotes returns up to limit of the newest progress entries, oldest first.
func (s *Store) GoalNotes(ctx context.Context, goalID string, limit int) ([]GoalNote, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, note, summary, steps_json, checkin_at, created_at FROM
		   (SELECT * FROM goal_notes WHERE goal_id = ? ORDER BY id DESC LIMIT ?) ORDER BY id`,
		goalID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoalNote
	for rows.Next() {
		var n GoalNote
		var steps string
		if err := rows.Scan(&n.ID, &n.Note, &n.Summary, &steps, &n.CheckinAt, &n.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(steps), &n.Steps); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// GoalTidy is a goal's on-screen text rewritten by TidyGoal.
type GoalTidy struct {
	Title, Objective, Instructions, Question, PrivateDetails string
	Plan                                                     []string
	// Notes maps a progress entry's id to its new text.
	Notes map[int64]string
}

// ErrGoalChanged means the goal was edited while it was being tidied.
var ErrGoalChanged = errors.New("the goal changed while it was being tidied")

// TidyGoal replaces the on-screen text of a goal still marked NeedsTidy, keeping
// what it replaces in original_json, and renames the goal's chat and notice to
// match. seen is the goal the new text was written from.
func (s *Store) TidyGoal(ctx context.Context, seen Goal, t GoalTidy) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	g, err := scanGoal(tx.QueryRowContext(ctx, `SELECT `+goalCols+` FROM goals WHERE id = ?`, seen.ID))
	if err != nil {
		return err
	}
	same := g.NeedsTidy && g.Title == seen.Title && g.Objective == seen.Objective && g.Question == seen.Question &&
		slices.EqualFunc(g.Plan, seen.Plan, func(a, b GoalStep) bool { return a.Text == b.Text })
	if !same || len(t.Plan) != len(g.Plan) {
		return ErrGoalChanged
	}
	original := map[string]any{"title": g.Title, "objective": g.Objective, "plan": g.Plan, "question": g.Question}
	notes := map[int64]string{}
	for id := range t.Notes {
		var old string
		err := tx.QueryRowContext(ctx, `SELECT note FROM goal_notes WHERE id = ? AND goal_id = ?`, id, g.ID).Scan(&old)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		notes[id] = old
		if _, err := tx.ExecContext(ctx, `UPDATE goal_notes SET note = ? WHERE id = ?`, t.Notes[id], id); err != nil {
			return err
		}
	}
	original["notes"] = notes
	kept, err := json.Marshal(original)
	if err != nil {
		return err
	}
	for i := range g.Plan {
		g.Plan[i].Text = t.Plan[i]
	}
	plan, err := planJSON(g.Plan)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE goals SET title = ?, objective = ?, instructions = ?, plan_json = ?, question = ?, private_details = ?,
		   needs_tidy = 0, original_json = ? WHERE id = ?`,
		t.Title, t.Objective, t.Instructions, plan, t.Question, t.PrivateDetails, string(kept), g.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET title = ? WHERE id = ? AND title = ?`,
		"Goal: "+t.Title, g.SessionID, "Goal: "+g.Title); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE notices SET title = ? WHERE title = ? AND (key = ? OR session_id = ?)`,
		t.Title, g.Title, "goal:"+g.ID, g.SessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteGoal removes the goal and its log. Its chat is left in place.
func (s *Store) DeleteGoal(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM goals WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearGoalQuestion drops the open question of the goal tracked by the
// session, if any: the user has answered in its chat, so the heartbeat may
// carry on with what was waiting for it.
func (s *Store) ClearGoalQuestion(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE goals SET question = '', card_id = '', state = '', resume_at = ? WHERE session_id = ? AND question != ''`, time.Now().UTC(), sessionID)
	return err
}

// SetGoalCard notes the card that asks the open question of the goal tracked by
// the session, if it has one.
func (s *Store) SetGoalCard(ctx context.Context, sessionID, cardID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE goals SET card_id = ? WHERE session_id = ? AND question != ''`, cardID, sessionID)
	return err
}

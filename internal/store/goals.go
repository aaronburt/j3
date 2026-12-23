package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const (
	GoalActive = "active"
	GoalPaused = "paused"
	GoalDone   = "done"

	// maxGoalNotes bounds a goal's progress log; the oldest entries are dropped.
	maxGoalNotes = 200
)

type GoalStep struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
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
}

type GoalNote struct {
	ID        int64
	Note      string
	CreatedAt time.Time
}

const goalCols = `id, title, objective, plan_json, schedule, status, question, session_id, next_check_at, last_check_at, last_check_status, created_at, updated_at, private_details`

func scanGoal(r scanner) (Goal, error) {
	var g Goal
	var plan string
	err := r.Scan(&g.ID, &g.Title, &g.Objective, &plan, &g.Schedule, &g.Status, &g.Question, &g.SessionID,
		&g.NextCheckAt, &g.LastCheckAt, &g.LastCheckStatus, &g.CreatedAt, &g.UpdatedAt, &g.PrivateDetails)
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
		`INSERT INTO goals (id, title, objective, plan_json, schedule, status, session_id, next_check_at, private_details) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.Title, g.Objective, plan, g.Schedule, g.Status, g.SessionID, g.NextCheckAt, g.PrivateDetails)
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

// MutateGoal applies change to the stored goal in one transaction and, when
// note is not empty afterwards, appends it to the progress log. An error from
// change leaves the goal untouched. change must not call the store.
func (s *Store) MutateGoal(ctx context.Context, id string, change func(g *Goal) (note string, err error)) (Goal, error) {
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
		   next_check_at = ?, last_check_at = ?, last_check_status = ?, private_details = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		g.Title, g.Objective, plan, g.Schedule, g.Status, g.Question, g.SessionID,
		g.NextCheckAt, g.LastCheckAt, g.LastCheckStatus, g.PrivateDetails, id); err != nil {
		return Goal{}, err
	}
	if note != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO goal_notes (goal_id, note) VALUES (?, ?)`, id, note); err != nil {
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
		`SELECT id, note, created_at FROM (SELECT id, note, created_at FROM goal_notes WHERE goal_id = ? ORDER BY id DESC LIMIT ?) ORDER BY id`,
		goalID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoalNote
	for rows.Next() {
		var n GoalNote
		if err := rows.Scan(&n.ID, &n.Note, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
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
// session, if any: the user has answered in its chat.
func (s *Store) ClearGoalQuestion(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE goals SET question = '' WHERE session_id = ? AND question != ''`, sessionID)
	return err
}

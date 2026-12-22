package store

import (
	"context"
	"time"
)

type CronJob struct {
	ID            string
	Name          string
	Schedule      string
	Prompt        string
	Provider      string
	Model         string
	MaxSteps      int
	Enabled       bool
	LastRunAt     *time.Time
	LastStatus    string
	LastSessionID string
	// SessionID is the chat the job was scheduled from; reports are posted
	// back there. Empty for jobs made on the Scheduled jobs page.
	SessionID string
	// RunOnce disables the job after its first scheduled run.
	RunOnce bool
	// LastReport is the last thing the job told the user.
	LastReport string
}

const cronCols = `id, name, schedule, prompt, provider, model, max_steps, enabled, last_run_at, last_status, last_session_id, session_id, run_once, last_report`

func (s *Store) SaveCron(ctx context.Context, j CronJob) error {
	if j.MaxSteps <= 0 {
		j.MaxSteps = 15
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cron_jobs (id, name, schedule, prompt, provider, model, max_steps, enabled, session_id, run_once)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name = excluded.name, schedule = excluded.schedule, prompt = excluded.prompt,
		   provider = excluded.provider, model = excluded.model, max_steps = excluded.max_steps, enabled = excluded.enabled,
		   last_report = CASE WHEN cron_jobs.prompt = excluded.prompt THEN cron_jobs.last_report ELSE '' END`,
		j.ID, j.Name, j.Schedule, j.Prompt, j.Provider, j.Model, j.MaxSteps, j.Enabled, j.SessionID, j.RunOnce)
	return err
}

func (s *Store) ListCrons(ctx context.Context) ([]CronJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cronCols+` FROM cron_jobs ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CronJob
	for rows.Next() {
		var j CronJob
		if err := rows.Scan(&j.ID, &j.Name, &j.Schedule, &j.Prompt, &j.Provider, &j.Model, &j.MaxSteps, &j.Enabled, &j.LastRunAt, &j.LastStatus, &j.LastSessionID, &j.SessionID, &j.RunOnce, &j.LastReport); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) RecordCronRun(ctx context.Context, id, status, sessionID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE cron_jobs SET last_run_at = CURRENT_TIMESTAMP, last_status = ?, last_session_id = ? WHERE id = ?`,
		status, sessionID, id)
	return err
}

func (s *Store) SetCronReport(ctx context.Context, id, report string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cron_jobs SET last_report = ? WHERE id = ?`, report, id)
	return err
}

func (s *Store) DisableCron(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cron_jobs SET enabled = 0 WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteCron(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cron_jobs WHERE id = ?`, id)
	return err
}

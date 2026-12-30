package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits on pinned mini-apps. Their pages and state are agent- or
// page-produced and therefore untrusted.
const (
	MaxApps             = 30
	MaxAppNameRunes     = 60
	MaxAppBytes         = 512 << 10
	MaxAppStateBytes    = 64 << 10
	MaxAppInstrBytes    = 4 << 10
	MaxAppScriptBytes   = 32 << 10
	appRefreshMaxSteps  = 15
	appRefreshJobPrefix = "Refresh "
)

// ErrAppInput marks an error caused by the caller's input.
var ErrAppInput = errors.New("invalid app")

// ErrAppStale means the page saved over data it had not seen.
var ErrAppStale = errors.New("this app has newer saved data")

func appErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrAppInput}, args...)...)
}

// App is a pinned mini-app. Schedule, Paused, LastRunAt and LastStatus come
// from its refresh job, if it has one. HTML is only filled by GetApp.
type App struct {
	ID   string
	Name string
	HTML string
	// RefreshScript is the Python that rewrites the page, or "". Like HTML it
	// is only filled by GetApp.
	RefreshScript string
	State         string
	StateRev      int64 // goes up with every save
	Card          bool  // simple enough to use on its card, without opening it
	Rev           int
	CronID        string
	Instructions  string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Schedule      string
	Paused        bool
	LastRunAt     *time.Time
	LastStatus    string
}

const appSelect = `SELECT a.id, a.name, %s, %s, a.state, a.state_rev, a.card, a.rev, a.cron_id, a.instructions, a.created_at, a.updated_at,
	COALESCE(j.schedule, ''), COALESCE(j.enabled = 0, 0), j.last_run_at, COALESCE(j.last_status, '')
	FROM apps a LEFT JOIN cron_jobs j ON j.id = a.cron_id`

func scanApp(r scanner) (App, error) {
	var a App
	err := r.Scan(&a.ID, &a.Name, &a.HTML, &a.RefreshScript, &a.State, &a.StateRev, &a.Card, &a.Rev, &a.CronID, &a.Instructions, &a.CreatedAt, &a.UpdatedAt,
		&a.Schedule, &a.Paused, &a.LastRunAt, &a.LastStatus)
	return a, err
}

// ListApps returns every app without its HTML, oldest first.
func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(appSelect, "''", "''")+` ORDER BY a.created_at, a.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetApp(ctx context.Context, id string) (App, error) {
	a, err := scanApp(s.db.QueryRowContext(ctx, fmt.Sprintf(appSelect, "a.html", "a.refresh_script")+` WHERE a.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

func checkAppName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxAppNameRunes || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", appErr("name must be 1 to %d characters on one line", MaxAppNameRunes)
	}
	return name, nil
}

func checkAppHTML(html string) error {
	if strings.TrimSpace(html) == "" || len(html) > MaxAppBytes || !utf8.ValidString(html) {
		return appErr("the page must be UTF-8 HTML of at most %d KB", MaxAppBytes>>10)
	}
	return nil
}

// SaveApp creates an app, or replaces the page of an existing one. With an
// empty id, an app with the same name (ignoring case) is updated; otherwise
// newID is used for the new app. Saved state survives updates.
func (s *Store) SaveApp(ctx context.Context, id, newID, name, html string) (App, error) {
	name, err := checkAppName(name)
	if err != nil {
		return App{}, err
	}
	if err := checkAppHTML(html); err != nil {
		return App{}, err
	}
	apps, err := s.ListApps(ctx)
	if err != nil {
		return App{}, err
	}
	var existing *App
	for i := range apps {
		if (id != "" && apps[i].ID == id) || (id == "" && strings.EqualFold(apps[i].Name, name)) {
			existing = &apps[i]
			break
		}
	}
	switch {
	case existing != nil:
		_, err = s.db.ExecContext(ctx,
			`UPDATE apps SET name = ?, html = ?, rev = rev + 1, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
			name, html, existing.ID)
		if err == nil && existing.CronID != "" && existing.Name != name {
			_, err = s.db.ExecContext(ctx, `UPDATE cron_jobs SET name = ? WHERE id = ?`, appRefreshJobPrefix+name, existing.CronID)
		}
		id = existing.ID
	case id != "":
		return App{}, ErrNotFound
	case len(apps) >= MaxApps:
		return App{}, appErr("there are already %d pinned apps; unpin one first", MaxApps)
	default:
		id = newID
		_, err = s.db.ExecContext(ctx, `INSERT INTO apps (id, name, html) VALUES (?, ?, ?)`, id, name, html)
	}
	if err != nil {
		return App{}, err
	}
	return s.GetApp(ctx, id)
}

// SetAppCard says whether the app is simple enough to use on its card.
func (s *Store) SetAppCard(ctx context.Context, id string, card bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE apps SET card = ? WHERE id = ?`, card, id)
	return err
}

// SetAppScript stores the script that refreshes the app. It lives here, not in
// the workspace, so only a save through core can change what runs.
func (s *Store) SetAppScript(ctx context.Context, id, script string) error {
	if strings.TrimSpace(script) == "" || len(script) > MaxAppScriptBytes || !utf8.ValidString(script) || strings.ContainsRune(script, 0) {
		return appErr("the refresh script must be UTF-8 text of at most %d KB", MaxAppScriptBytes>>10)
	}
	a, err := s.GetApp(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE apps SET refresh_script = ? WHERE id = ?`, script, id); err != nil {
		return err
	}
	if a.CronID == "" {
		return nil
	}
	// A job made before the app had a script has the old steps in its prompt.
	_, err = s.db.ExecContext(ctx, `UPDATE cron_jobs SET prompt = ? WHERE id = ?`, refreshPrompt(a, a.Instructions), a.CronID)
	return err
}

// SetAppState replaces the data the app's page saved and returns its new
// revision. state must be JSON. With a base, the revision the page last saw,
// it fails with ErrAppStale if something else has saved since.
func (s *Store) SetAppState(ctx context.Context, id, state string, base *int64) (int64, error) {
	if len(state) > MaxAppStateBytes || !json.Valid([]byte(state)) {
		return 0, appErr("state must be JSON of at most %d KB", MaxAppStateBytes>>10)
	}
	var rev int64
	err := s.db.QueryRowContext(ctx,
		`UPDATE apps SET state = ?1, state_rev = state_rev + 1 WHERE id = ?2 AND (?3 IS NULL OR state_rev = ?3) RETURNING state_rev`,
		state, id, base).Scan(&rev)
	if !errors.Is(err, sql.ErrNoRows) {
		return rev, err
	}
	if _, err := s.GetApp(ctx, id); err != nil {
		return 0, err
	}
	return 0, ErrAppStale
}

// refreshPrompt tells a scheduled run how to update the app. The scheduler
// adds how to stay quiet.
func refreshPrompt(a App, instructions string) string {
	return fmt.Sprintf("Refresh the pinned mini-app %q (id %s). Call app_update with that id, which runs the app's refresh script. "+
		"If it works, you are done: do not rewrite the script or the page. "+
		"If the app has no script or the script fails, call app_read to get its current page, script and saved data. "+
		"Where the information can be fetched by a script, write one and save it with app_save, then call app_update; otherwise "+
		"gather up-to-date information and publish the new page with app_save using the same id. "+
		"Keep the layout and anything the user saved, and update any last-updated time on the page. If nothing needs to change, do not save. "+
		"The user sees the new page under Apps, so only report changes they should be told about.\n\nWhat to keep updated:\n%s",
		a.Name, a.ID, instructions)
}

// SetAppSchedule makes job the app's refresh job, or removes the job when
// job.Schedule is empty. The job's name and prompt are derived from the app;
// an app that already has a job keeps it and only changes its schedule. The
// caller must have validated the schedule and must reload the scheduler
// afterwards.
func (s *Store) SetAppSchedule(ctx context.Context, id string, job CronJob, instructions string) (CronJob, error) {
	a, err := s.GetApp(ctx, id)
	if err != nil {
		return CronJob{}, err
	}
	if job.Schedule == "" {
		if a.CronID != "" {
			if err := s.DeleteCron(ctx, a.CronID); err != nil {
				return CronJob{}, err
			}
		}
		_, err = s.db.ExecContext(ctx, `UPDATE apps SET cron_id = '', instructions = '' WHERE id = ?`, id)
		return CronJob{}, err
	}
	instructions = strings.TrimSpace(instructions)
	if instructions == "" || len(instructions) > MaxAppInstrBytes {
		return CronJob{}, appErr("instructions must be 1 to %d KB", MaxAppInstrBytes>>10)
	}
	jobs, err := s.ListCrons(ctx)
	if err != nil {
		return CronJob{}, err
	}
	schedule := job.Schedule
	for _, j := range jobs {
		if j.ID == a.CronID {
			job = j
			break
		}
	}
	job.Schedule = schedule
	job.Name = appRefreshJobPrefix + a.Name
	job.Prompt = refreshPrompt(a, instructions)
	job.Enabled = true
	job.RunOnce = false
	if job.MaxSteps <= 0 {
		job.MaxSteps = appRefreshMaxSteps
	}
	if err := s.SaveCron(ctx, job); err != nil {
		return CronJob{}, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE apps SET cron_id = ?, instructions = ? WHERE id = ?`, job.ID, instructions, id)
	return job, err
}

// DeleteApp unpins an app and removes its refresh job.
func (s *Store) DeleteApp(ctx context.Context, id string) error {
	a, err := s.GetApp(ctx, id)
	if err != nil {
		return err
	}
	if a.CronID != "" {
		if err := s.DeleteCron(ctx, a.CronID); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id)
	return err
}

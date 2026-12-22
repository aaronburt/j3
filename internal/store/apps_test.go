package store

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestApps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a, err := s.SaveApp(ctx, "", "a1", " Habits ", "<p>one</p>")
	if err != nil || a.ID != "a1" || a.Name != "Habits" || a.Rev != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	if err := s.SetAppState(ctx, "a1", `{"done":[1]}`); err != nil {
		t.Fatal(err)
	}
	// The same name updates the app and keeps what the user saved.
	a, err = s.SaveApp(ctx, "", "a2", "habits", "<p>two</p>")
	if err != nil || a.ID != "a1" || a.Rev != 2 || a.HTML != "<p>two</p>" || a.State != `{"done":[1]}` {
		t.Fatalf("%+v %v", a, err)
	}

	for name, err := range map[string]error{
		"empty name": saveErr(s, "", "", "<p>"),
		"long name":  saveErr(s, "", strings.Repeat("n", MaxAppNameRunes+1), "<p>"),
		"newline":    saveErr(s, "", "a\nb", "<p>"),
		"empty page": saveErr(s, "", "x", " "),
		"huge page":  saveErr(s, "", "x", strings.Repeat("x", MaxAppBytes+1)),
		"bad state":  s.SetAppState(ctx, "a1", "{"),
		"huge state": s.SetAppState(ctx, "a1", `"`+strings.Repeat("x", MaxAppStateBytes)+`"`),
	} {
		if !errors.Is(err, ErrAppInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := saveErr(s, "nope", "x", "<p>"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.SetAppState(ctx, "nope", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}

	job, err := s.SetAppSchedule(ctx, "a1", CronJob{ID: "j1", Schedule: "0 7 * * *", SessionID: "chat"}, "add today")
	if err != nil || job.Name != "Refresh habits" || !strings.Contains(job.Prompt, "add today") || !strings.Contains(job.Prompt, "id a1") {
		t.Fatalf("%+v %v", job, err)
	}
	// Rescheduling keeps the one job.
	if _, err := s.SetAppSchedule(ctx, "a1", CronJob{ID: "j2", Schedule: "0 8 * * *"}, "add today"); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.ListCrons(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != "j1" || jobs[0].Schedule != "0 8 * * *" || jobs[0].SessionID != "chat" {
		t.Fatalf("%+v %v", jobs, err)
	}
	if a, err = s.GetApp(ctx, "a1"); err != nil || a.Schedule != "0 8 * * *" || a.CronID != "j1" || a.Paused {
		t.Fatalf("%+v %v", a, err)
	}
	// A job deleted from Scheduled jobs leaves the app unscheduled.
	if err := s.DeleteCron(ctx, "j1"); err != nil {
		t.Fatal(err)
	}
	if a, err = s.GetApp(ctx, "a1"); err != nil || a.Schedule != "" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := s.SetAppSchedule(ctx, "a1", CronJob{ID: "j3", Schedule: "0 7 * * *"}, "x"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteApp(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ = s.ListCrons(ctx); len(jobs) != 0 {
		t.Fatalf("job outlived its app: %+v", jobs)
	}

	for i := range MaxApps {
		if _, err := s.SaveApp(ctx, "", "n"+strconv.Itoa(i), "app "+strconv.Itoa(i), "<p>"); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveErr(s, "", "one too many", "<p>"); !errors.Is(err, ErrAppInput) {
		t.Fatal(err)
	}
}

func saveErr(s *Store, id, name, html string) error {
	_, err := s.SaveApp(context.Background(), id, "new", name, html)
	return err
}

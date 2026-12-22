package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func TestZonedSchedule(t *testing.T) {
	for _, tc := range []struct{ schedule, zone, want string }{
		{" 0 9 * * * ", "Europe/London", "CRON_TZ=Europe/London 0 9 * * *"},
		{"CRON_TZ=Asia/Tokyo 0 9 * * *", "Europe/London", "CRON_TZ=Asia/Tokyo 0 9 * * *"},
		{"TZ=Asia/Tokyo 0 9 * * *", "Europe/London", "TZ=Asia/Tokyo 0 9 * * *"},
		{"0 9 * * *", "", "0 9 * * *"},
		{"", "Europe/London", ""},
	} {
		if got := ZonedSchedule(tc.schedule, tc.zone); got != tc.want {
			t.Errorf("ZonedSchedule(%q, %q) = %q, want %q", tc.schedule, tc.zone, got, tc.want)
		}
	}
	for _, bad := range []string{"CRON_TZ=UTC", "TZ=", "CRON_TZ=Mars/Base 0 9 * * *"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Errorf("ParseSchedule(%q) succeeded", bad)
		}
	}
	// 09:00 stays 09:00 local across the clock change.
	sched, err := ParseSchedule("CRON_TZ=Europe/London 0 9 * * *")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		after time.Time
		hour  int
	}{{time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), 9}, {time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC), 8}} {
		if got := sched.Next(tc.after).UTC().Hour(); got != tc.hour {
			t.Errorf("next after %s is at %d UTC, want %d", tc.after, got, tc.hour)
		}
	}
	for name, want := range map[string]bool{"Europe/London": true, "UTC": true, "": false, "Local": false, "Europe/ London": false, "../etc/passwd": false} {
		if ValidTimeZone(name) != want {
			t.Errorf("ValidTimeZone(%q) != %v", name, want)
		}
	}
}

func TestChatSchedulesUseTheUsersZone(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sess := store.Session{ID: "chat", Title: "Chat", Provider: "p", Model: "m"}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Store: st, Scheduler: &zoneScheduler{}}
	call := func(name, args string) string {
		t.Helper()
		out := a.RunTool(withSession(ctx, "chat"), name, args, "")
		if strings.HasPrefix(out, "error:") {
			t.Fatal(out)
		}
		return out
	}

	// A schedule saved before the zone is known keeps running on server time.
	call("goal_create", `{"title":"Old","objective":"o","schedule":"0 9 * * *"}`)
	if strings.Contains(a.system(ctx, sess), "User's time zone") {
		t.Fatal("prompt names a zone before one is known")
	}
	if err := st.SetDetectedTimeZone(ctx, "Europe/Paris"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTimeZoneChoice(ctx, "Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	if prompt := a.system(ctx, sess); !strings.Contains(prompt, "User's time zone: Asia/Tokyo") {
		t.Fatal(prompt)
	}

	const zoned = "CRON_TZ=Asia/Tokyo 0 9 * * *"
	if got := a.preview(ctx, llm.ToolCall{Name: "schedule_create", Arguments: `{"name":"n","schedule":"0 9 * * *","prompt":"p"}`}); !strings.Contains(got, zoned) {
		t.Fatal(got)
	}
	if got := a.preview(ctx, llm.ToolCall{Name: "goal_create", Arguments: `{"title":"T","objective":"o","schedule":"0 9 * * *"}`}); !strings.Contains(got, zoned) || !strings.Contains(got, "09:00 JST") {
		t.Fatal(got)
	}
	call("schedule_create", `{"name":"n","schedule":"0 9 * * *","prompt":"p"}`)
	jobs, err := st.ListCrons(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Schedule != zoned {
		t.Fatalf("%v %+v", err, jobs)
	}
	if out := call("goal_create", `{"title":"New","objective":"o","schedule":"0 9 * * *"}`); !strings.Contains(out, "09:00 JST") {
		t.Fatal(out)
	}

	goals, err := st.ListGoals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range goals {
		want := zoned
		if g.Title == "Old" {
			want = "0 9 * * *"
			// Repeating the current schedule does not move it.
			call("goal_update", `{"goal_id":"`+g.ID+`","schedule":"0 9 * * *"}`)
			if got := a.preview(ctx, llm.ToolCall{Name: "goal_update", Arguments: `{"goal_id":"` + g.ID + `","schedule":"0 9 * * *"}`}); strings.Contains(got, "CRON_TZ") {
				t.Fatal(got)
			}
		}
		got, err := st.GetGoal(ctx, g.ID)
		if err != nil || got.Schedule != want {
			t.Fatalf("%v %q schedule %q, want %q", err, g.Title, got.Schedule, want)
		}
	}
}

type zoneScheduler struct{ fakeScheduler }

func (*zoneScheduler) Validate(s string) error {
	_, err := ParseSchedule(s)
	return err
}

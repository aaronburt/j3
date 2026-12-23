package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/store"
)

func TestNotices(t *testing.T) {
	ts, srv, st := newTestServerWithStore(t, &approvalLLM{})
	client := loginClient(t, ts)
	ctx := context.Background()

	list := func() []noticeJSON {
		t.Helper()
		resp, err := client.Get(ts.URL + "/api/notices")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out []noticeJSON
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("list: %d %v", resp.StatusCode, err)
		}
		return out
	}
	dismiss := func(path string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/notices"+path, nil)
		req.Header.Set("Origin", ts.URL)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// The sign-in itself came from a browser the server had not seen.
	first := list()
	if len(first) != 1 || first[0].Kind != "sign_in" {
		t.Fatalf("after sign-in: %+v", first)
	}

	// A job's newest result replaces its last one, and a quiet run says nothing.
	job := store.CronJob{ID: "j1", Name: "Backups"}
	srv.DeliverScheduled(ctx, cron.Result{Job: job, SessionID: "run1", Status: "error: boom"})
	failed := list()
	if len(failed) != 2 || failed[0].Kind != "job_failed" || failed[0].Title != "Backups" || failed[0].SessionID != "run1" {
		t.Fatalf("after failure: %+v", failed)
	}
	srv.DeliverScheduled(ctx, cron.Result{Job: job, SessionID: "run2", Status: "ok"})
	srv.DeliverScheduled(ctx, cron.Result{Job: job, SessionID: "run3", Status: "error: again"})
	again := list()
	if len(again) != 2 || again[0].SessionID != "run3" {
		t.Fatalf("after second failure: %+v", again)
	}
	// Dismissing the replaced notice must not hide the new one.
	if code := dismiss(fmt.Sprintf("/%d", failed[0].ID)); code != http.StatusNotFound {
		t.Fatalf("dismiss replaced: %d", code)
	}

	// A goal's question is listed until it is answered.
	goal := store.Goal{ID: "g1", Title: "Garden", Objective: "o", Status: "active", SessionID: createSession(t, client, ts), Question: "Which days?"}
	if err := st.CreateGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateGoal(ctx, "g1", func(g *store.Goal) (string, error) { g.Question = "Which days?"; return "", nil }); err != nil {
		t.Fatal(err)
	}
	srv.DeliverCheckin(cron.Checkin{Goal: goal, Status: "ok", AlreadyAsked: true})
	if got := list(); len(got) != 2 {
		t.Fatalf("a heartbeat repeated an open question: %+v", got)
	}
	srv.DeliverCheckin(cron.Checkin{Goal: goal, Status: "ok"})
	if got := list(); len(got) != 3 || got[0].Kind != "question" || got[0].Question != "Which days?" {
		t.Fatalf("after question: %+v", got)
	}
	if err := st.ClearGoalQuestion(ctx, goal.SessionID); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 2 {
		t.Fatalf("after answer: %+v", got)
	}

	// Dismissing all leaves what arrived after the list was read.
	upTo := list()[0].ID
	srv.addNotice(store.Notice{Key: "job:j2", Kind: "report", Title: "Later"})
	if code := dismiss(fmt.Sprintf("?up_to=%d", upTo)); code != http.StatusNoContent {
		t.Fatalf("dismiss all: %d", code)
	}
	left := list()
	if len(left) != 1 || left[0].Title != "Later" {
		t.Fatalf("after dismiss all: %+v", left)
	}
	if code := dismiss(fmt.Sprintf("/%d", left[0].ID)); code != http.StatusNoContent || len(list()) != 0 {
		t.Fatalf("dismiss one: %d %+v", code, list())
	}
	if code := dismiss(""); code != http.StatusBadRequest {
		t.Fatalf("dismiss all without a limit: %d", code)
	}

	// A blocked host is noted once a day, even after it is dismissed and core restarts.
	blocked := func() int {
		n := 0
		for _, x := range list() {
			if x.Kind == "blocked" && x.Title == "ads.example" {
				n++
			}
		}
		return n
	}
	srv.NoticeBlocked("ads.example")
	srv.NoticeBlocked("ads.example")
	for deadline := time.Now().Add(5 * time.Second); blocked() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("blocked host was not noted")
		}
	}
	if n := blocked(); n != 1 {
		t.Fatalf("%d notices for one host", n)
	}
	dismiss(fmt.Sprintf("/%d", list()[0].ID))
	if noticed, err := st.NoticedToday(ctx, "blocked:ads.example"); err != nil || !noticed {
		t.Fatalf("dismissed host forgotten: %v %v", noticed, err)
	}
}

func TestBlockedHostsAreBounded(t *testing.T) {
	var b blockedHosts
	now := time.Now()
	for i := range maxBlockedNotices {
		if !b.first(fmt.Sprintf("h%d.example", i), now) {
			t.Fatalf("host %d refused", i)
		}
	}
	if b.first("one-more.example", now) || b.first("h0.example", now) {
		t.Fatal("over the daily limit")
	}
	if !b.first("h0.example", now.Add(25*time.Hour)) {
		t.Fatal("a new day should allow it again")
	}
}

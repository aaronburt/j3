package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

func TestGoalsAPI(t *testing.T) {
	ts, _, st := newTestServerWithStore(t, nil)
	client := loginClient(t, ts)
	do := func(method, path, body string, want int) goalJSON {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
		}
		var g goalJSON
		json.Unmarshal(raw, &g)
		return g
	}

	do("POST", "/api/goals", `{"title":"","objective":"o"}`, http.StatusBadRequest)
	do("POST", "/api/goals", `{"title":"t","objective":"o","schedule":"nonsense"}`, http.StatusBadRequest)
	g := do("POST", "/api/goals", `{"title":"Ship","objective":"Ship v2","schedule":"CRON_TZ=Europe/London 0 9 * * *"}`, http.StatusCreated)
	if g.Status != "active" || g.NextCheckAt == nil || len(g.Plan) != 0 {
		t.Fatalf("%+v", g)
	}
	if sess, err := st.GetSession(t.Context(), g.SessionID); err != nil || sess.Title != "Goal: Ship" {
		t.Fatalf("%v %+v", err, sess)
	}

	// Editing the plan leaves the other fields and the pending check-in alone.
	u := do("PUT", "/api/goals/"+g.ID, `{"plan":[{"text":"write it","done":true}]}`, http.StatusOK)
	if u.Title != "Ship" || len(u.Plan) != 1 || !u.Plan[0].Done || !u.NextCheckAt.Equal(*g.NextCheckAt) {
		t.Fatalf("%+v", u)
	}
	// Ticking a step leaves an old goal due for tidying; retyping its text does not.
	if _, err := st.MutateGoal(t.Context(), g.ID, func(x *store.Goal) (string, error) {
		x.NeedsTidy = true
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	do("PUT", "/api/goals/"+g.ID, `{"title":"Ship","plan":[{"text":"write it"}]}`, http.StatusOK)
	if got, _ := st.GetGoal(t.Context(), g.ID); !got.NeedsTidy {
		t.Fatal("an unrelated edit cancelled the tidy")
	}
	if e := do("PUT", "/api/goals/"+g.ID, `{"objective":"Ship v3","instructions":"Ask before tagging."}`, http.StatusOK); e.Instructions != "Ask before tagging." {
		t.Fatalf("%+v", e)
	}
	if got, _ := st.GetGoal(t.Context(), g.ID); got.NeedsTidy {
		t.Fatal("the user's own text would be rewritten")
	}
	do("PUT", "/api/goals/"+g.ID, `{"deadline":"31 May"}`, http.StatusBadRequest)
	if d := do("PUT", "/api/goals/"+g.ID, `{"deadline":"2027-05-31"}`, http.StatusOK); d.Deadline != "2027-05-31" || d.Answer != "" {
		t.Fatalf("%+v", d)
	}
	if p := do("PUT", "/api/goals/"+g.ID, `{"status":"paused"}`, http.StatusOK); p.NextCheckAt != nil {
		t.Fatalf("%+v", p)
	}
	if _, err := st.MutateGoal(t.Context(), g.ID, func(x *store.Goal) (string, error) {
		x.Question = "which day?"
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearGoalQuestion(t.Context(), g.SessionID); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetGoal(t.Context(), g.ID); err != nil || got.Question != "" {
		t.Fatalf("%v %q", err, got.Question)
	}
	do("PUT", "/api/goals/"+g.ID, `{"status":"later"}`, http.StatusBadRequest)
	do("PUT", "/api/goals/none", `{}`, http.StatusNotFound)
	do("POST", "/api/goals/"+g.ID+"/check", ``, http.StatusServiceUnavailable)
	if err := st.SetDetectedTimeZone(t.Context(), "Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	if got := do("POST", "/api/goals", `{"title":"Zoned","objective":"o","schedule":"0 9 * * *"}`, http.StatusCreated); got.Schedule != "CRON_TZ=Asia/Tokyo 0 9 * * *" {
		t.Fatalf("%q", got.Schedule)
	}
	if got := do("PUT", "/api/goals/"+g.ID, `{"schedule":"0 8 * * *"}`, http.StatusOK); got.Schedule != "CRON_TZ=Asia/Tokyo 0 8 * * *" {
		t.Fatalf("%q", got.Schedule)
	}
	do("DELETE", "/api/goals/"+g.ID, ``, http.StatusNoContent)
	do("DELETE", "/api/goals/"+g.ID, ``, http.StatusNotFound)
}

type fakeGoalControl struct{ woken []string }

func (f *fakeGoalControl) CheckNow(string) error { return nil }
func (f *fakeGoalControl) Wake(id string)        { f.woken = append(f.woken, id) }

func TestGoalWorkStartsAtOnce(t *testing.T) {
	_, s, st := newTestServerWithStore(t, nil)
	control := &fakeGoalControl{}
	s.Goals = control
	call := func(h http.HandlerFunc, id, body string) goalJSON {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		var g goalJSON
		if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil || w.Code >= 300 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return g
	}
	woken := func(want int, after string) {
		t.Helper()
		if len(control.woken) != want {
			t.Fatalf("%s: woken %v, want %d", after, control.woken, want)
		}
	}
	g := call(s.createGoal, "", `{"title":"T","objective":"O","plan":[{"text":"one"},{"text":"two"}]}`)
	woken(1, "created with no schedule")
	call(s.updateGoal, g.ID, `{"title":"U"}`)
	woken(1, "renamed")
	call(s.updateGoal, g.ID, `{"objective":"P"}`)
	woken(2, "new objective")

	if _, err := st.MutateGoal(t.Context(), g.ID, func(x *store.Goal) (string, error) {
		x.State, x.Question, x.ResumeAt = store.StateNeedsUser, "Which?", nil
		x.Plan[0].Done, x.Plan[0].Proof = true, "found it"
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	s.wakeGoalOf(g.SessionID)
	woken(2, "still waiting for the user")
	if err := st.ClearGoalQuestion(t.Context(), g.SessionID); err != nil {
		t.Fatal(err)
	}
	s.wakeGoalOf(g.SessionID)
	woken(3, "answered")

	// The edit form sends only text and ticks.
	u := call(s.updateGoal, g.ID, `{"plan":[{"text":"one","done":true},{"text":"three"}]}`)
	if u.Plan[0].Proof != "found it" || u.Plan[1].Proof != "" {
		t.Fatalf("%+v", u.Plan)
	}
}

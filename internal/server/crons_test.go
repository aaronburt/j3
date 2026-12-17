package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

type fakeCron struct {
	mu        sync.Mutex
	reloads   int
	reloadErr error
	run       []string
	runErr    error
}

func (f *fakeCron) Reload(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloads++
	return f.reloadErr
}

func (f *fakeCron) RunNow(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runErr != nil {
		return f.runErr
	}
	f.run = append(f.run, id)
	return nil
}

func (f *fakeCron) counts() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reloads, append([]string(nil), f.run...)
}

func doRequest(t *testing.T, client *http.Client, method, url, body string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func newCronServer(t *testing.T) (*httptest.Server, *http.Client, *Server, *fakeCron) {
	t.Helper()
	ts, srv := newTestServer(t, &fakeLLM{})
	fc := &fakeCron{}
	srv.Cron = fc
	srv.Config.Store(&config.RuntimeConfig{
		DefaultProvider: "p",
		DefaultModel:    "m",
		MaxSteps:        3,
		Providers:       map[string]config.Provider{"p": {Name: "p"}},
	})
	return ts, loginClient(t, ts), srv, fc
}

func TestListCrons(t *testing.T) {
	ts, client, srv, _ := newCronServer(t)
	resp, body := doRequest(t, client, "GET", ts.URL+"/api/crons", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	job := store.CronJob{ID: "c1", Name: "daily", Schedule: "0 9 * * *", Prompt: "say hi", MaxSteps: 7, Enabled: true}
	if err := srv.Store.SaveCron(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.RecordCronRun(context.Background(), "c1", "ok", "s1"); err != nil {
		t.Fatal(err)
	}
	resp, body = doRequest(t, client, "GET", ts.URL+"/api/crons", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var raw []map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 {
		t.Fatalf("%s", body)
	}
	for _, key := range []string{"id", "name", "schedule", "prompt", "provider", "model", "max_steps", "enabled", "last_run_at", "last_status", "last_session_id"} {
		if _, ok := raw[0][key]; !ok {
			t.Errorf("missing key %q in %s", key, body)
		}
	}
	row := raw[0]
	if row["id"] != "c1" || row["name"] != "daily" || row["schedule"] != "0 9 * * *" || row["prompt"] != "say hi" || row["max_steps"] != float64(7) || row["enabled"] != true || row["last_status"] != "ok" || row["last_session_id"] != "s1" || row["last_run_at"] == nil {
		t.Fatalf("%v", row)
	}
}

func TestCreateCron(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	resp, body := doRequest(t, client, "POST", ts.URL+"/api/crons", `{"name":"daily","schedule":"0 9 * * *","prompt":"say hi"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var created cronJSON
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "daily" || created.Schedule != "0 9 * * *" || created.Prompt != "say hi" || created.MaxSteps != 15 || !created.Enabled {
		t.Fatalf("%+v", created)
	}
	if reloads, _ := fc.counts(); reloads != 1 {
		t.Fatalf("reloads %d", reloads)
	}
	jobs, err := srv.Store.ListCrons(context.Background())
	if err != nil || len(jobs) != 1 || jobs[0].ID != created.ID {
		t.Fatalf("%+v %v", jobs, err)
	}

	resp, body = doRequest(t, client, "POST", ts.URL+"/api/crons", `{"name":"weekly","schedule":"0 9 * * 1","prompt":"report","provider":"p","model":"m","max_steps":5,"enabled":false}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var second cronJSON
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatal(err)
	}
	if second.Provider != "p" || second.Model != "m" || second.MaxSteps != 5 || second.Enabled {
		t.Fatalf("%+v", second)
	}
	if reloads, _ := fc.counts(); reloads != 2 {
		t.Fatalf("reloads %d", reloads)
	}
}

func TestCreateCronValidation(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	longPrompt := strings.Repeat("x", 8<<10+1)
	cases := []struct {
		name string
		body string
	}{
		{"invalid json", `{`},
		{"empty name", `{"name":"","schedule":"0 9 * * *","prompt":"hi"}`},
		{"long name", `{"name":"` + strings.Repeat("a", 81) + `","schedule":"0 9 * * *","prompt":"hi"}`},
		{"bad schedule", `{"name":"n","schedule":"not a schedule","prompt":"hi"}`},
		{"four fields", `{"name":"n","schedule":"0 9 * *","prompt":"hi"}`},
		{"empty prompt", `{"name":"n","schedule":"0 9 * * *","prompt":""}`},
		{"blank prompt", `{"name":"n","schedule":"0 9 * * *","prompt":"   "}`},
		{"long prompt", `{"name":"n","schedule":"0 9 * * *","prompt":"` + longPrompt + `"}`},
		{"max steps high", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","max_steps":51}`},
		{"max steps negative", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","max_steps":-1}`},
		{"max steps zero", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","max_steps":0}`},
		{"provider only", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","provider":"p"}`},
		{"model only", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","model":"m"}`},
		{"unknown provider", `{"name":"n","schedule":"0 9 * * *","prompt":"hi","provider":"nope","model":"m"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := doRequest(t, client, "POST", ts.URL+"/api/crons", tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
			var out map[string]string
			if err := json.Unmarshal(body, &out); err != nil || out["error"] == "" {
				t.Fatalf("error body %s", body)
			}
		})
	}
	jobs, err := srv.Store.ListCrons(context.Background())
	if err != nil || len(jobs) != 0 {
		t.Fatalf("%+v %v", jobs, err)
	}
	if reloads, _ := fc.counts(); reloads != 0 {
		t.Fatalf("reloads %d", reloads)
	}
}

func TestUpdateCron(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	resp, body := doRequest(t, client, "PUT", ts.URL+"/api/crons/missing", `{"name":"n","schedule":"0 9 * * *","prompt":"hi"}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if err := srv.Store.SaveCron(context.Background(), store.CronJob{ID: "c1", Name: "old", Schedule: "0 9 * * *", Prompt: "old", MaxSteps: 5, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.RecordCronRun(context.Background(), "c1", "ok", "s1"); err != nil {
		t.Fatal(err)
	}
	resp, body = doRequest(t, client, "PUT", ts.URL+"/api/crons/c1", `{"name":"new","schedule":"*/5 * * * *","prompt":"new prompt","max_steps":9,"enabled":false}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var updated cronJSON
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ID != "c1" || updated.Name != "new" || updated.Schedule != "*/5 * * * *" || updated.Prompt != "new prompt" || updated.MaxSteps != 9 || updated.Enabled || updated.LastStatus != "ok" || updated.LastSessionID != "s1" || updated.LastRunAt == nil {
		t.Fatalf("%+v", updated)
	}
	if reloads, _ := fc.counts(); reloads != 1 {
		t.Fatalf("reloads %d", reloads)
	}

	resp, body = doRequest(t, client, "PUT", ts.URL+"/api/crons/c1", `{"name":"keep","schedule":"0 9 * * *","prompt":"hi"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.MaxSteps != 9 {
		t.Fatalf("%+v", updated)
	}

	resp, body = doRequest(t, client, "PUT", ts.URL+"/api/crons/c1", `{"name":"bad","schedule":"nope","prompt":"hi"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}

	resp, body = doRequest(t, client, "PUT", ts.URL+"/api/crons/c1", `{"name":"zero","schedule":"0 9 * * *","prompt":"hi","max_steps":0}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func TestCronEndpointsUnavailableWithoutScheduler(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	cases := []struct{ method, path, body string }{
		{"GET", "/api/crons", ""},
		{"POST", "/api/crons", `{"name":"n","schedule":"0 9 * * *","prompt":"hi"}`},
		{"PUT", "/api/crons/c1", `{"name":"n","schedule":"0 9 * * *","prompt":"hi"}`},
		{"DELETE", "/api/crons/c1", ""},
		{"POST", "/api/crons/c1/run", ""},
	}
	for _, tc := range cases {
		resp, body := doRequest(t, client, tc.method, ts.URL+tc.path, tc.body)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, resp.StatusCode, body)
		}
		var out map[string]string
		if err := json.Unmarshal(body, &out); err != nil || out["error"] != "cron scheduler unavailable" {
			t.Fatalf("%s %s: %s", tc.method, tc.path, body)
		}
	}
}

func TestDeleteCron(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	resp, body := doRequest(t, client, "DELETE", ts.URL+"/api/crons/missing", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if err := srv.Store.SaveCron(context.Background(), store.CronJob{ID: "c1", Name: "n", Schedule: "0 9 * * *", Prompt: "hi", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resp, body = doRequest(t, client, "DELETE", ts.URL+"/api/crons/c1", "")
	if resp.StatusCode != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if reloads, _ := fc.counts(); reloads != 1 {
		t.Fatalf("reloads %d", reloads)
	}
	jobs, err := srv.Store.ListCrons(context.Background())
	if err != nil || len(jobs) != 0 {
		t.Fatalf("%+v %v", jobs, err)
	}
}

func TestRunCron(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	resp, body := doRequest(t, client, "POST", ts.URL+"/api/crons/missing/run", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if err := srv.Store.SaveCron(context.Background(), store.CronJob{ID: "c1", Name: "n", Schedule: "0 9 * * *", Prompt: "hi", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resp, body = doRequest(t, client, "POST", ts.URL+"/api/crons/c1/run", "")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	_, runs := fc.counts()
	if len(runs) != 1 || runs[0] != "c1" {
		t.Fatalf("runs %v", runs)
	}
	fc.mu.Lock()
	fc.runErr = errors.New("boom")
	fc.mu.Unlock()
	resp, body = doRequest(t, client, "POST", ts.URL+"/api/crons/c1/run", "")
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

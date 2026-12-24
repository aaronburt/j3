package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAppEndpoints(t *testing.T) {
	ts, client, srv, fc := newCronServer(t)
	ws := &uploadWorkspace{files: map[string][]byte{
		uploadDir + "/0a-habits.html": []byte("<!doctype html><title>h</title><p>hi</p>"),
		uploadDir + "/0a-notes.txt":   []byte("hi"),
	}}
	srv.Agent.Workspace = ws

	if resp, _ := doRequest(t, http.DefaultClient, "GET", ts.URL+"/api/apps", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("unauthenticated list", resp.Status)
	}
	for _, path := range []string{"/workspace/secret.html", uploadDir + "/../x.html", uploadDir + "/0a-notes.txt"} {
		body, _ := json.Marshal(map[string]string{"name": "x", "path": path})
		if resp, out := doRequest(t, client, "POST", ts.URL+"/api/apps", string(body)); resp.StatusCode != http.StatusBadRequest {
			t.Fatal(path, resp.Status, string(out))
		}
	}

	pin := `{"name":"Habits","path":"` + uploadDir + `/0a-habits.html"}`
	var first, second appJSON
	resp, out := doRequest(t, client, "POST", ts.URL+"/api/apps", pin)
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(out, &first) != nil {
		t.Fatal(resp.Status, string(out))
	}
	// Pinning again makes a second app, not a silent overwrite.
	_, out = doRequest(t, client, "POST", ts.URL+"/api/apps", pin)
	if json.Unmarshal(out, &second) != nil || second.ID == first.ID || second.Name != "Habits 2" {
		t.Fatal(string(out))
	}

	base := ts.URL + "/api/apps/" + first.ID
	if resp, out := doRequest(t, client, "PUT", base+"/state", `{"state":{"x":"</script><script>alert(1)"}}`); resp.StatusCode != http.StatusOK || !strings.Contains(string(out), `"state_rev":1`) {
		t.Fatal(resp.Status, string(out))
	}
	if resp, _ := doRequest(t, client, "PUT", base+"/state", `{"state":"`+strings.Repeat("x", 70<<10)+`"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatal("oversized state", resp.Status)
	}
	if resp, out := doRequest(t, client, "PUT", base+"/state", `{"state":1,"base":0}`); resp.StatusCode != http.StatusConflict {
		t.Fatal("stale state", resp.Status, string(out))
	}
	resp, out = doRequest(t, client, "GET", base+"/page", "")
	page := string(out)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Security-Policy") != htmlUploadCSP {
		t.Fatal(resp.Status, resp.Header)
	}
	if !strings.HasPrefix(page, "<!doctype html><script>window.jammy=") || strings.Count(page, "</script>") != 1 || !strings.Contains(page, `\u003c/script\u003e`) {
		t.Fatal(page)
	}

	resp, out = doRequest(t, client, "PUT", base+"/schedule", `{"schedule":"0 7 * * *","instructions":"add today"}`)
	var scheduled appJSON
	if resp.StatusCode != http.StatusOK || json.Unmarshal(out, &scheduled) != nil || scheduled.CronID == "" || scheduled.Instructions != "add today" {
		t.Fatal(resp.Status, string(out))
	}
	for _, bad := range []string{`{"schedule":"nope","instructions":"x"}`, `{"schedule":"0 7 * * *","instructions":""}`} {
		if resp, _ := doRequest(t, client, "PUT", base+"/schedule", bad); resp.StatusCode != http.StatusBadRequest {
			t.Fatal(bad, resp.Status)
		}
	}

	if resp, out := doRequest(t, client, "DELETE", base, ""); resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp.Status, string(out))
	}
	jobs, err := srv.Store.ListCrons(t.Context())
	if err != nil || len(jobs) != 0 {
		t.Fatal(jobs, err)
	}
	if reloads, _ := fc.counts(); reloads < 2 {
		t.Fatal("scheduler not reloaded", reloads)
	}
	if resp, _ := doRequest(t, client, "GET", base+"/page", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatal("deleted app served", resp.Status)
	}
}

func TestAppBridgeThemesThePage(t *testing.T) {
	got := withAppBridge("<!doctype html><style>html{background:red}</style>", "{}", 0)
	// The page's own style comes after Jammy's defaults, so it wins.
	base, own := strings.Index(got, appBaseStyle), strings.Index(got, "background:red")
	if !strings.Contains(got, appThemeScript+"</script>") || base < 0 || own < base {
		t.Fatal(got)
	}
}

func TestAppBridgeWithoutDoctypeOrState(t *testing.T) {
	got := withAppBridge("<p>x</p>", "", 0)
	if !strings.HasPrefix(got, "<!DOCTYPE html><script>window.jammy=Object.freeze({state:null,") || !strings.HasSuffix(got, "<p>x</p>") {
		t.Fatal(got)
	}
}

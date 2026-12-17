package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func sendJSON(t *testing.T, client *http.Client, method, url, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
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
	return resp
}

func TestBrainSoulAndMemory(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)

	resp := sendJSON(t, client, http.MethodGet, ts.URL+"/api/soul", "")
	var soul contentJSON
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&soul) != nil || strings.TrimSpace(soul.Content) == "" {
		t.Fatalf("get soul: %d %+v", resp.StatusCode, soul)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodPut, ts.URL+"/api/soul", `{"content":"custom soul"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put soul: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/soul", "")
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&soul) != nil || soul.Content != "custom soul" {
		t.Fatalf("get soul after put: %d %+v", resp.StatusCode, soul)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/memory", "")
	var mem memoryJSON
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&mem) != nil || mem.Content != "" || mem.Cap != 8192 {
		t.Fatalf("get memory: %d %+v", resp.StatusCode, mem)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodPut, ts.URL+"/api/memory", `{"content":"remember this"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put memory: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/memory", "")
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&mem) != nil || mem.Content != "remember this" || mem.Cap != 8192 {
		t.Fatalf("get memory after put: %d %+v", resp.StatusCode, mem)
	}
	resp.Body.Close()

	big := `{"content":"` + strings.Repeat("x", 65<<10) + `"}`
	for _, path := range []string{"/api/soul", "/api/memory"} {
		resp = sendJSON(t, client, http.MethodPut, ts.URL+path, big)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("put %s oversized: %d", path, resp.StatusCode)
		}
		resp = sendJSON(t, client, http.MethodPut, ts.URL+path, `not json`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("put %s invalid: %d", path, resp.StatusCode)
		}
	}
}

func TestBrainSkills(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)

	resp := sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills", "")
	var list []skillJSON
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&list) != nil || len(list) != 0 {
		t.Fatalf("empty skills: %d %+v", resp.StatusCode, list)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodPut, ts.URL+"/api/skills/deploy", `{"description":"Ship the service","body":"line1\nline2\n"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put skill: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills", "")
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&list) != nil || len(list) != 1 || list[0].Name != "deploy" || list[0].Description != "Ship the service" {
		t.Fatalf("skills after put: %d %+v", resp.StatusCode, list)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills/deploy", "")
	var detail skillDetailJSON
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&detail) != nil ||
		detail.Name != "deploy" || detail.Description != "Ship the service" || detail.Body != "line1\nline2\n" {
		t.Fatalf("get skill: %d %+v", resp.StatusCode, detail)
	}
	resp.Body.Close()

	resp = sendJSON(t, client, http.MethodPut, ts.URL+"/api/skills/Upper", `{"description":"x","body":"y"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("put invalid name: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodPut, ts.URL+"/api/skills/other", `{"description":"two\nlines","body":"y"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("put invalid description: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills/missing", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get missing skill: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodDelete, ts.URL+"/api/skills/deploy", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete skill: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills/deploy", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get deleted skill: %d", resp.StatusCode)
	}

	resp = sendJSON(t, client, http.MethodGet, ts.URL+"/api/skills", "")
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&list) != nil || len(list) != 0 {
		t.Fatalf("skills after delete: %d %+v", resp.StatusCode, list)
	}
	resp.Body.Close()
}

func TestBrainRoutesRequireAuth(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/soul", ""},
		{http.MethodPut, "/api/soul", `{"content":"x"}`},
		{http.MethodGet, "/api/memory", ""},
		{http.MethodPut, "/api/memory", `{"content":"x"}`},
		{http.MethodGet, "/api/skills", ""},
		{http.MethodGet, "/api/skills/demo", ""},
		{http.MethodPut, "/api/skills/demo", `{"description":"d","body":"b"}`},
		{http.MethodDelete, "/api/skills/demo", ""},
	}
	for _, tc := range cases {
		resp := sendJSON(t, http.DefaultClient, tc.method, ts.URL+tc.path, tc.body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", tc.method, tc.path, resp.StatusCode)
		}
	}
}

func TestBrainSkillTraversalRejected(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	cases := []struct {
		method string
		body   string
	}{
		{http.MethodGet, ""},
		{http.MethodPut, `{"description":"x","body":"y"}`},
		{http.MethodDelete, ""},
	}
	for _, tc := range cases {
		resp := sendJSON(t, client, tc.method, ts.URL+"/api/skills/..%2Fx", tc.body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s traversal: %d", tc.method, resp.StatusCode)
		}
	}
}

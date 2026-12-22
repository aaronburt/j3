package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/store"
)

func newMCPSettingsServer(t *testing.T) (*httptest.Server, *config.Holder, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cipher, err := config.NewCipher(testCipherKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewHolder(&config.RuntimeConfig{
		Providers:  map[string]config.Provider{},
		MaxSteps:   3,
		MCPServers: []config.MCPServer{{Name: "keep", URL: "http://keep.example/mcp"}},
	})
	srv := &Server{
		Store:       st,
		Config:      cfg,
		Cipher:      cipher,
		Agent:       &agent.Agent{Store: st, Config: cfg},
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, cfg, st
}

func putMCP(t *testing.T, client *http.Client, ts *httptest.Server, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, ts.URL+"/api/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	raw, _ := json.Marshal(out)
	return resp, string(raw)
}

func TestPutMCPServers(t *testing.T) {
	ts, cfg, st := newMCPSettingsServer(t)
	cipher, err := config.NewCipher(testCipherKey)
	if err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, ts)
	resp, body := putMCP(t, client, ts, `{"servers":[{"name":"alpha_1","url":"https://mcp.example/sse","headers":{"Authorization":"Bearer secret-token","X-Api-Key":"k"}}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "secret-token") || strings.Contains(body, `"X-Api-Key"`) {
		t.Fatalf("response leaked headers: %s", body)
	}
	got := cfg.Load().MCPServers
	if len(got) != 1 || got[0].Name != "alpha_1" || got[0].URL != "https://mcp.example/sse" || got[0].Headers["Authorization"] != "Bearer secret-token" || got[0].Headers["X-Api-Key"] != "k" {
		t.Fatalf("servers %+v", got)
	}
	loaded, err := config.Load(context.Background(), st, cipher)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.MCPServers) != 1 || loaded.MCPServers[0].Headers["Authorization"] != "Bearer secret-token" {
		t.Fatalf("persisted servers %+v", loaded.MCPServers)
	}

	resp, body = putMCP(t, client, ts, `{"servers":[]}`)
	if resp.StatusCode != http.StatusOK || len(cfg.Load().MCPServers) != 0 {
		t.Fatalf("clear: %d %s %+v", resp.StatusCode, body, cfg.Load().MCPServers)
	}
	loaded, err = config.Load(context.Background(), st, cipher)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.MCPServers) != 0 {
		t.Fatalf("persisted servers after clear %+v", loaded.MCPServers)
	}
}

func TestPutMCPRequiresAuth(t *testing.T) {
	ts, _, _ := newMCPSettingsServer(t)
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/mcp", strings.NewReader(`{"servers":[]}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestPutMCPValidation(t *testing.T) {
	many := make([]map[string]any, 9)
	for i := range many {
		many[i] = map[string]any{"name": "s" + string(rune('a'+i)), "url": "https://example.com/mcp"}
	}
	cases := []struct {
		name string
		body string
	}{
		{"bad json", `{`},
		{"missing servers", `{}`},
		{"both fields", `{"servers":[],"mcp_servers":[]}`},
		{"empty name", `{"servers":[{"name":"","url":"https://example.com/mcp"}]}`},
		{"upper name", `{"servers":[{"name":"Alpha","url":"https://example.com/mcp"}]}`},
		{"hyphen name", `{"servers":[{"name":"a-b","url":"https://example.com/mcp"}]}`},
		{"space name", `{"servers":[{"name":"a b","url":"https://example.com/mcp"}]}`},
		{"long name", `{"servers":[{"name":"` + strings.Repeat("a", 33) + `","url":"https://example.com/mcp"}]}`},
		{"dot name", `{"servers":[{"name":"a.b","url":"https://example.com/mcp"}]}`},
		{"empty url", `{"servers":[{"name":"a","url":""}]}`},
		{"ftp url", `{"servers":[{"name":"a","url":"ftp://example.com/mcp"}]}`},
		{"relative url", `{"servers":[{"name":"a","url":"/mcp"}]}`},
		{"no host", `{"servers":[{"name":"a","url":"https:///mcp"}]}`},
		{"user and pass", `{"servers":[{"name":"a","url":"http://user:pass@example.com/mcp"}]}`},
		{"user only", `{"servers":[{"name":"a","url":"https://user@example.com/mcp"}]}`},
		{"duplicate name", `{"servers":[{"name":"a","url":"https://example.com/mcp"},{"name":"a","url":"https://example.com/other"}]}`},
		{"bad header name", `{"servers":[{"name":"a","url":"https://example.com/mcp","headers":{"Bad Name":"x"}}]}`},
		{"bad header value", `{"servers":[{"name":"a","url":"https://example.com/mcp","headers":{"X-Test":"x\r\ny"}}]}`},
	}
	ts, cfg, _ := newMCPSettingsServer(t)
	client := loginClient(t, ts)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := putMCP(t, client, ts, tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d body %s", resp.StatusCode, body)
			}
			got := cfg.Load().MCPServers
			if len(got) != 1 || got[0].Name != "keep" || got[0].URL != "http://keep.example/mcp" {
				t.Fatalf("config changed on invalid input: %+v", got)
			}
		})
	}
	t.Run("too many", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{"servers": many})
		resp, body := putMCP(t, client, ts, string(raw))
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status %d body %s", resp.StatusCode, body)
		}
	})
	for _, body := range []string{
		`{"servers":[{"name":"a","url":"http://example.com/mcp"}]}`,
		`{"mcp_servers":[{"name":"` + strings.Repeat("a", 32) + `","url":"https://example.com/mcp"}]}`,
	} {
		resp, out := putMCP(t, client, ts, body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("valid body %s: status %d body %s", body, resp.StatusCode, out)
		}
	}
}

// Headers are never sent to a client, so a client saving the list cannot send
// them back.
func TestPutMCPKeepsHeadersLeftOut(t *testing.T) {
	ts, cfg, _ := newMCPSettingsServer(t)
	client := loginClient(t, ts)
	put := func(body string) {
		t.Helper()
		if resp, out := putMCP(t, client, ts, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d body %s", resp.StatusCode, out)
		}
	}
	headers := func(name string) string { // the Authorization header held for name
		for _, s := range cfg.Load().MCPServers {
			if s.Name == name {
				return s.Headers["Authorization"]
			}
		}
		return ""
	}
	put(`{"servers":[{"name":"a","url":"https://a.example/mcp","headers":{"Authorization":"Bearer a"}}]}`)

	// Adding another server keeps the first one's headers.
	put(`{"servers":[{"name":"a","url":"https://a.example/mcp"},{"name":"b","url":"https://b.example/mcp"}]}`)
	if got := headers("a"); got != "Bearer a" {
		t.Fatalf("headers after adding a server: %q", got)
	}
	// They do not follow the name to another address.
	put(`{"servers":[{"name":"a","url":"https://elsewhere.example/mcp"}]}`)
	if got := headers("a"); got != "" {
		t.Fatalf("headers followed a new URL: %q", got)
	}
	// An empty object clears them.
	put(`{"servers":[{"name":"a","url":"https://a.example/mcp","headers":{"Authorization":"Bearer a"}}]}`)
	put(`{"servers":[{"name":"a","url":"https://a.example/mcp","headers":{}}]}`)
	if got := headers("a"); got != "" {
		t.Fatalf("headers not cleared: %q", got)
	}
}

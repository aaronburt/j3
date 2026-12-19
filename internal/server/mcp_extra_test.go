package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type fakeMCPControlLLM struct {
	fakeLLM
	statuses   []llm.MCPClientStatus
	testResult *llm.MCPTestResult
	refreshed  string
	reconn     string
}

func (f *fakeMCPControlLLM) MCPStatuses(context.Context) ([]llm.MCPClientStatus, error) {
	return f.statuses, nil
}
func (f *fakeMCPControlLLM) RefreshMCPServer(_ context.Context, name string) (int, error) {
	f.refreshed = name
	return 3, nil
}
func (f *fakeMCPControlLLM) ReconnectMCPServer(name string) error {
	f.reconn = name
	return nil
}
func (f *fakeMCPControlLLM) TestMCPServer(_ context.Context, _ config.MCPServer) (*llm.MCPTestResult, error) {
	return f.testResult, nil
}

func TestMCPEndpoints(t *testing.T) {
	fl := &fakeMCPControlLLM{
		statuses:   []llm.MCPClientStatus{{Name: "docs", State: "healthy", ToolCount: 2, ResourceCount: 1}},
		testResult: &llm.MCPTestResult{OK: true, ToolCount: 2, ResourceCount: 1, Tools: []string{"search", "get"}},
	}
	ts, srv := newTestServerWith(t, fl, nil)
	rc := cloneRuntime(srv.Config.Load())
	rc.MCPServers = []config.MCPServer{{Name: "docs", URL: "https://mcp.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer secret"}}}
	srv.Config.Store(rc)
	client := loginClient(t, ts)

	// GET /api/mcp omits header secrets
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/mcp", "")
	if status != http.StatusOK || string(body) == "" {
		t.Fatalf("list status=%d body=%s", status, body)
	}
	if got := string(body); json.Valid(body) && (got == "" || len(got) > 0 && containsSecret(got, "secret")) {
		t.Fatalf("GET /api/mcp leaked header secret: %s", got)
	}

	// GET /api/mcp/status
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/mcp/status", "")
	if status != http.StatusOK || !containsSecret(string(body), "healthy") {
		t.Fatalf("status=%d body=%s", status, body)
	}

	// POST /api/mcp/test validates URL and returns test result
	if status, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/mcp/test", `{"name":"docs","url":"ftp://bad"}`); status != http.StatusBadRequest {
		t.Fatalf("bad url status=%d want 400", status)
	}
	if status, body = doJSON(t, client, http.MethodPost, ts.URL+"/api/mcp/test", `{"name":"docs","url":"https://mcp.example.com/mcp"}`); status != http.StatusOK || !containsSecret(string(body), `"ok":true`) {
		t.Fatalf("test status=%d body=%s", status, body)
	}

	// Refresh & Reconnect
	if status, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/mcp/docs/refresh", ""); status != http.StatusOK || fl.refreshed != "docs" {
		t.Fatalf("refresh status=%d refreshed=%q", status, fl.refreshed)
	}
	if status, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/mcp/docs/reconnect", ""); status != http.StatusOK || fl.reconn != "docs" {
		t.Fatalf("reconnect status=%d reconn=%q", status, fl.reconn)
	}
}

func containsSecret(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

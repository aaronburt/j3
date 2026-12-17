package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

func newFakeMCPServer(t *testing.T, check func(*http.Request)) *httptest.Server {
	t.Helper()
	s := server.NewMCPServer("fake", "1.0.0", server.WithToolCapabilities(true))
	s.AddTool(mcpgo.NewTool("echo_tool", mcpgo.WithString("text", mcpgo.Required())), func(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		text, _ := req.GetArguments()["text"].(string)
		return mcpgo.NewToolResultText("echo:" + text), nil
	})
	s.AddTool(mcpgo.NewTool("big_tool"), func(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return mcpgo.NewToolResultText(strings.Repeat("x", 4096)), nil
	})
	streamable := server.NewStreamableHTTPServer(s)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		streamable.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

func TestMCPToolsAndExecute(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	ts := newFakeMCPServer(t, func(r *http.Request) {
		mu.Lock()
		seen["Authorization"] = r.Header.Get("Authorization")
		seen["X-Api-Key"] = r.Header.Get("X-Api-Key")
		mu.Unlock()
	})
	rc := baseConfig()
	rc.MCPServers = []config.MCPServer{{
		Name:    "alpha",
		URL:     ts.URL + "/mcp",
		Headers: map[string]string{"Authorization": "Bearer test-token", "X-Api-Key": "test-key"},
	}}
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected LLM request")
	}, rc)
	tools := c.MCPTools(context.Background())
	names := map[string]bool{}
	for _, tool := range tools {
		if tool.Function != nil {
			names[tool.Function.Name] = true
		}
	}
	if len(tools) != 2 || !names["mcp_alpha_echo_tool"] || !names["mcp_alpha_big_tool"] {
		t.Fatalf("tools %+v", tools)
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_alpha_echo_tool", `{"text":"hi"}`)
	if err != nil || out != "echo:hi" {
		t.Fatalf("execute = %q, %v", out, err)
	}
	if _, err := c.ExecuteMCPTool(context.Background(), "mcp_nope_echo_tool", `{}`); err == nil {
		t.Fatal("expected unknown tool error")
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["Authorization"] != "Bearer test-token" || seen["X-Api-Key"] != "test-key" {
		t.Fatalf("headers seen %v", seen)
	}
}

func TestMCPConfigChangeReloads(t *testing.T) {
	ts := newFakeMCPServer(t, nil)
	rc := baseConfig()
	holder := config.NewHolder(rc)
	c, err := New(context.Background(), holder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if got := c.MCPTools(context.Background()); len(got) != 0 {
		t.Fatalf("tools before config %+v", got)
	}
	next := *rc
	next.MCPServers = []config.MCPServer{{Name: "alpha", URL: ts.URL + "/mcp"}}
	holder.Store(&next)
	tools := c.MCPTools(context.Background())
	names := map[string]bool{}
	for _, tool := range tools {
		if tool.Function != nil {
			names[tool.Function.Name] = true
		}
	}
	if len(tools) != 2 || !names["mcp_alpha_echo_tool"] || !names["mcp_alpha_big_tool"] {
		t.Fatalf("tools after config %+v", tools)
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_alpha_big_tool", `{}`)
	if err != nil || len(out) != 4096 {
		t.Fatalf("big tool = %d bytes, %v", len(out), err)
	}
	empty := next
	empty.MCPServers = nil
	holder.Store(&empty)
	if got := c.MCPTools(context.Background()); len(got) != 0 {
		t.Fatalf("tools after clearing %+v", got)
	}
}

func TestMCPSSEConnection(t *testing.T) {
	s := server.NewMCPServer("legacy", "1.0.0", server.WithToolCapabilities(true))
	s.AddTool(mcpgo.NewTool("echo_tool", mcpgo.WithString("text", mcpgo.Required())), func(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		text, _ := req.GetArguments()["text"].(string)
		return mcpgo.NewToolResultText("sse:" + text), nil
	})
	sseSrv := server.NewSSEServer(s)
	ts := httptest.NewServer(sseSrv)
	t.Cleanup(func() {
		sseSrv.CloseSessions()
		ts.Close()
	})
	rc := baseConfig()
	rc.MCPServers = []config.MCPServer{{Name: "legacy", URL: ts.URL + "/sse"}}
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected LLM request")
	}, rc)
	tools := c.MCPTools(context.Background())
	if len(tools) != 1 || tools[0].Function == nil || tools[0].Function.Name != "mcp_legacy_echo_tool" {
		t.Fatalf("tools %+v", tools)
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_legacy_echo_tool", `{"text":"hi"}`)
	if err != nil || out != "sse:hi" {
		t.Fatalf("execute = %q, %v", out, err)
	}
}

func TestMatchMCPToolLongestServer(t *testing.T) {
	servers := []config.MCPServer{{Name: "a", URL: "http://x/mcp"}, {Name: "a_b", URL: "http://y/mcp"}}
	server, tool, ok := matchMCPTool("mcp_a_b_echo", servers)
	if !ok || server != "a_b" || tool != "echo" {
		t.Fatalf("got %q %q %v", server, tool, ok)
	}
	server, tool, ok = matchMCPTool("mcp_a_echo", servers)
	if !ok || server != "a" || tool != "echo" {
		t.Fatalf("got %q %q %v", server, tool, ok)
	}
	if _, _, ok := matchMCPTool("mcp_a_", servers); ok {
		t.Fatal("empty tool accepted")
	}
}

func TestMCPMessageText(t *testing.T) {
	text := "hello"
	msg := &schemas.ChatMessage{Content: &schemas.ChatMessageContent{ContentStr: &text}}
	got, err := mcpMessageText(msg)
	if err != nil || got != "hello" {
		t.Fatalf("string content = %q, %v", got, err)
	}
	block := "world"
	msg = &schemas.ChatMessage{Content: &schemas.ChatMessageContent{ContentBlocks: []schemas.ChatContentBlock{{Type: schemas.ChatContentBlockTypeText, Text: &block}}}}
	got, err = mcpMessageText(msg)
	if err != nil || got != "world" {
		t.Fatalf("block content = %q, %v", got, err)
	}
	if _, err := mcpMessageText(&schemas.ChatMessage{Content: &schemas.ChatMessageContent{}}); err == nil {
		t.Fatal("empty content accepted")
	}
	if _, err := mcpMessageText(nil); err == nil {
		t.Fatal("nil message accepted")
	}
}

package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

func allowPrivateMCPForTest(t *testing.T) {
	t.Helper()
	old := mcpRequirePublicTarget
	mcpRequirePublicTarget = false
	t.Cleanup(func() { mcpRequirePublicTarget = old })
}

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
	s.AddTool(mcpgo.NewTool("fail_tool"), func(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return mcpgo.NewToolResultError("boom"), nil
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

func newToolMCPServer(t *testing.T, toolName, reply string) *httptest.Server {
	t.Helper()
	s := server.NewMCPServer("fake", "1.0.0", server.WithToolCapabilities(true))
	s.AddTool(mcpgo.NewTool(toolName), func(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return mcpgo.NewToolResultText(reply), nil
	})
	ts := httptest.NewServer(server.NewStreamableHTTPServer(s))
	t.Cleanup(ts.Close)
	return ts
}

func newFakeLLMServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		sse(w, `{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestMCPStatusesEmpty(t *testing.T) {
	c := newClient(t, func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected LLM request")
	}, baseConfig())
	statuses, err := c.MCPStatuses(context.Background())
	if err != nil || len(statuses) != 0 {
		t.Fatalf("statuses=%+v err=%v", statuses, err)
	}
}

func TestMCPToolsAndExecute(t *testing.T) {
	allowPrivateMCPForTest(t)
	t.Setenv("OPENAI_API_KEY", "resolved-secret")
	var mu sync.Mutex
	seen := map[string]string{}
	ts := newFakeMCPServer(t, func(r *http.Request) {
		mu.Lock()
		seen["Authorization"] = r.Header.Get("Authorization")
		seen["X-Api-Key"] = r.Header.Get("X-Api-Key")
		seen["X-Env-Literal"] = r.Header.Get("X-Env-Literal")
		mu.Unlock()
	})
	rc := baseConfig()
	rc.MCPServers = []config.MCPServer{{
		Name: "alpha",
		URL:  ts.URL + "/mcp",
		Headers: map[string]string{
			"Authorization": "Bearer test-token",
			"X-Api-Key":     "test-key",
			"X-Env-Literal": "env.OPENAI_API_KEY",
		},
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
	if len(tools) != 3 || !names["mcp_alpha_echo_tool"] || !names["mcp_alpha_big_tool"] || !names["mcp_alpha_fail_tool"] {
		t.Fatalf("tools %+v", tools)
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_alpha_echo_tool", `{"text":"hi"}`)
	if err != nil || out != "echo:hi" {
		t.Fatalf("execute = %q, %v", out, err)
	}
	if _, err := c.ExecuteMCPTool(context.Background(), "mcp_alpha_fail_tool", `{}`); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("fail tool err = %v", err)
	}
	if _, err := c.ExecuteMCPTool(context.Background(), "mcp_nope_echo_tool", `{}`); err == nil {
		t.Fatal("expected unknown tool error")
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["Authorization"] != "Bearer test-token" || seen["X-Api-Key"] != "test-key" || seen["X-Env-Literal"] != "env.OPENAI_API_KEY" {
		t.Fatalf("headers seen %v", seen)
	}
}

func TestMCPSecretsArePlainText(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "resolved-secret")
	servers := []config.MCPServer{{
		Name: "alpha",
		URL:  "https://example.com/mcp",
		Headers: map[string]string{
			"Authorization": "env.OPENAI_API_KEY",
			"X-Api-Key":     "vault.secret/path",
		},
	}}
	clients, err := mcpClients(servers)
	if err != nil || len(clients) != 1 {
		t.Fatalf("clients %+v %v", clients, err)
	}
	c := clients[0]
	if !c.RequirePublicTarget {
		t.Fatal("RequirePublicTarget must default to true")
	}
	if c.ConnectionString == nil || c.ConnectionString.SecretType != schemas.SecretTypePlainText || c.ConnectionString.Val != servers[0].URL || c.ConnectionString.GetValue() != servers[0].URL {
		t.Fatalf("connection string %+v", c.ConnectionString)
	}
	for k, want := range servers[0].Headers {
		got, ok := c.Headers[k]
		if !ok || got.SecretType != schemas.SecretTypePlainText || got.Val != want || got.GetValue() != want || got.IsFromSecret() {
			t.Fatalf("header %s = %+v, want plain %q", k, got, want)
		}
	}
}

func TestMCPClientRejectsUserinfo(t *testing.T) {
	for _, raw := range []string{"http://user:pass@example.com/mcp", "https://user@example.com/mcp"} {
		if _, err := mcpClients([]config.MCPServer{{Name: "alpha", URL: raw}}); err == nil || !strings.Contains(err.Error(), "credentials") {
			t.Fatalf("url %s: err = %v", raw, err)
		}
	}
}

func TestMCPPrivateTargetsRequirePublicTarget(t *testing.T) {
	old := mcpRequirePublicTarget
	mcpRequirePublicTarget = true
	t.Cleanup(func() { mcpRequirePublicTarget = old })
	targets := []string{
		"http://127.0.0.1:8080/mcp",
		"http://172.31.0.3:9222",
		"http://jammy-search:8080/mcp",
		"http://10.0.0.5:3000/mcp",
		"http://169.254.169.254/latest/meta-data",
	}
	for _, raw := range targets {
		clients, err := mcpClients([]config.MCPServer{{Name: "probe", URL: raw}})
		if err != nil || len(clients) != 1 || !clients[0].RequirePublicTarget {
			t.Fatalf("target %s: clients %+v err %v", raw, clients, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		b, err := initBifrost(ctx, config.NewHolder(baseConfig()), []config.MCPServer{{Name: "probe", URL: raw}})
		cancel()
		if err != nil {
			t.Fatalf("target %s: init err %v", raw, err)
		}
		if tools := b.GetAvailableMCPTools(schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)); len(tools) != 0 {
			b.Shutdown()
			t.Fatalf("target %s: tools %+v", raw, tools)
		}
		b.Shutdown()
	}
	var hits atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(local.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	b, err := initBifrost(ctx, config.NewHolder(baseConfig()), []config.MCPServer{{Name: "local", URL: local.URL + "/mcp"}})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Shutdown)
	if got := hits.Load(); got != 0 {
		t.Fatalf("SSRF target received %d requests", got)
	}
	if tools := b.GetAvailableMCPTools(schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)); len(tools) != 0 {
		t.Fatalf("tools from blocked target %+v", tools)
	}
}

func TestMCPConfigChangeReloads(t *testing.T) {
	allowPrivateMCPForTest(t)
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
	if len(tools) != 3 || !names["mcp_alpha_echo_tool"] || !names["mcp_alpha_big_tool"] || !names["mcp_alpha_fail_tool"] {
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

func TestMCPClientSurvivesTurnContextCancel(t *testing.T) {
	allowPrivateMCPForTest(t)
	llmTs := newFakeLLMServer(t, nil)
	mcpTs := newFakeMCPServer(t, nil)
	rc := baseConfig()
	p := rc.Providers["openai"]
	p.BaseURL = llmTs.URL
	rc.Providers["openai"] = p
	holder := config.NewHolder(rc)
	c, err := New(context.Background(), holder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	next := *rc
	next.MCPServers = []config.MCPServer{{Name: "alpha", URL: mcpTs.URL + "/mcp"}}
	holder.Store(&next)
	turnCtx, cancel := context.WithCancel(context.Background())
	if _, err := c.StreamTurn(turnCtx, "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {}); err != nil {
		t.Fatal(err)
	}
	cancel()
	tools := c.MCPTools(context.Background())
	if len(tools) == 0 {
		t.Fatal("MCP tools died after turn context cancel")
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_alpha_echo_tool", `{"text":"after"}`)
	if err != nil || out != "echo:after" {
		t.Fatalf("MCP execute after cancel = %q, %v", out, err)
	}
	ctx, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	if _, err := c.StreamTurn(ctx, "openai", "m", []schemas.ChatMessage{userMsg("again")}, nil, func(string) {}); err != nil {
		t.Fatalf("LLM after turn context cancel: %v", err)
	}
}

func TestMCPClientCloseNoResurrection(t *testing.T) {
	allowPrivateMCPForTest(t)
	var llmHits, betaHits atomic.Int32
	llmTs := newFakeLLMServer(t, &llmHits)
	mcpTs := newFakeMCPServer(t, nil)
	betaTs := newFakeMCPServer(t, func(*http.Request) { betaHits.Add(1) })
	rc := baseConfig()
	p := rc.Providers["openai"]
	p.BaseURL = llmTs.URL
	rc.Providers["openai"] = p
	rc.MCPServers = []config.MCPServer{{Name: "alpha", URL: mcpTs.URL + "/mcp"}}
	holder := config.NewHolder(rc)
	c, err := New(context.Background(), holder)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.MCPTools(context.Background()); len(got) == 0 {
		t.Fatal("expected tools before close")
	}
	c.Close()
	before := llmHits.Load()
	if got := c.MCPTools(context.Background()); len(got) != 0 {
		t.Fatalf("tools after close %+v", got)
	}
	next := *rc
	next.MCPServers = []config.MCPServer{{Name: "beta", URL: betaTs.URL + "/mcp"}}
	holder.Store(&next)
	if got := c.MCPTools(context.Background()); len(got) != 0 {
		t.Fatalf("tools resurrected %+v", got)
	}
	if _, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {}); !errors.Is(err, errClientClosed) {
		t.Fatalf("StreamTurn err = %v", err)
	}
	if _, err := c.ExecuteMCPTool(context.Background(), "mcp_beta_echo_tool", `{}`); !errors.Is(err, errClientClosed) {
		t.Fatalf("ExecuteMCPTool err = %v", err)
	}
	if got := llmHits.Load(); got != before {
		t.Fatalf("closed client sent LLM request")
	}
	if got := betaHits.Load(); got != 0 {
		t.Fatalf("closed client connected to new MCP server %d times", got)
	}
	c.Close()
}

func TestMCPSSEConnection(t *testing.T) {
	allowPrivateMCPForTest(t)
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

func TestMCPUnderscoreServerRouting(t *testing.T) {
	allowPrivateMCPForTest(t)
	aTs := newToolMCPServer(t, "b_echo", "from_a")
	abTs := newToolMCPServer(t, "echo", "from_a_b")
	rc := baseConfig()
	rc.MCPServers = []config.MCPServer{
		{Name: "a", URL: aTs.URL + "/mcp"},
		{Name: "a_b", URL: abTs.URL + "/mcp"},
	}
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
	if len(tools) != 2 || !names["mcp_a_b_echo"] || !names["mcp_a_b-echo"] {
		t.Fatalf("tools %+v", tools)
	}
	out, err := c.ExecuteMCPTool(context.Background(), "mcp_a_b_echo", `{}`)
	if err != nil || out != "from_a" {
		t.Fatalf("mcp_a_b_echo = %q, %v", out, err)
	}
	out, err = c.ExecuteMCPTool(context.Background(), "mcp_a_b-echo", `{}`)
	if err != nil || out != "from_a_b" {
		t.Fatalf("mcp_a_b-echo = %q, %v", out, err)
	}
	server, ok := c.MCPServerForTool(context.Background(), "mcp_a_b_echo")
	if !ok || server != "a" {
		t.Fatalf("resolver = %q %v", server, ok)
	}
	server, ok = c.MCPServerForTool(context.Background(), "mcp_a_b-echo")
	if !ok || server != "a_b" {
		t.Fatalf("resolver = %q %v", server, ok)
	}
	rc2 := baseConfig()
	rc2.MCPServers = []config.MCPServer{{Name: "a_b", URL: abTs.URL + "/mcp"}}
	c2 := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected LLM request")
	}, rc2)
	tools = c2.MCPTools(context.Background())
	if len(tools) != 1 || tools[0].Function == nil || tools[0].Function.Name != "mcp_a_b_echo" {
		t.Fatalf("tools single underscore server %+v", tools)
	}
	out, err = c2.ExecuteMCPTool(context.Background(), "mcp_a_b_echo", `{}`)
	if err != nil || out != "from_a_b" {
		t.Fatalf("single underscore execute = %q, %v", out, err)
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
	isErr := true
	errText := "boom"
	msg = &schemas.ChatMessage{
		Content:         &schemas.ChatMessageContent{ContentStr: &errText},
		ChatToolMessage: &schemas.ChatToolMessage{IsError: &isErr},
	}
	if _, err := mcpMessageText(msg); err == nil || err.Error() != "boom" {
		t.Fatalf("error content = %v", err)
	}
}

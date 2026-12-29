package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type mcpLLM struct {
	*scriptedLLM
	mu        sync.Mutex
	tools     []schemas.ChatTool
	seenTools [][]schemas.ChatTool
	calls     []string
	result    string
	err       error
}

func (m *mcpLLM) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	m.mu.Lock()
	m.seenTools = append(m.seenTools, tools)
	m.mu.Unlock()
	return m.scriptedLLM.StreamTurn(ctx, provider, model, msgs, tools, onDelta)
}

func (m *mcpLLM) MCPTools(context.Context) []schemas.ChatTool {
	return m.tools
}

func (m *mcpLLM) ExecuteMCPTool(_ context.Context, name, arguments string) (string, error) {
	m.mu.Lock()
	m.calls = append(m.calls, name+" "+arguments)
	m.mu.Unlock()
	return m.result, m.err
}

func testMCPDef(name string) schemas.ChatTool {
	return schemas.ChatTool{Type: schemas.ChatToolTypeFunction, Function: &schemas.ChatToolFunction{
		Name:        name,
		Description: schemas.Ptr("test mcp tool"),
	}}
}

func TestMCPToolsIncludedAndRouted(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "mcp_alpha_echo_tool", `{"text":"hi"}`),
		{Text: "done"},
	}}
	m := &mcpLLM{scriptedLLM: script, tools: []schemas.ChatTool{testMCPDef("mcp_alpha_echo_tool")}, result: "echo: hi"}
	a, _ := setup(t, m)
	a.Config = config.NewHolder(&config.RuntimeConfig{
		MCPServers: []config.MCPServer{{Name: "alpha", URL: "http://example.com/mcp"}},
		Approvals:  map[string]string{"mcp_alpha_echo_tool": "auto"},
	})
	var events []Event
	if err := a.Run(context.Background(), "s", "use mcp", func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.seenTools) == 0 {
		t.Fatal("no tools sent")
	}
	found := false
	for _, def := range m.seenTools[0] {
		if def.Function != nil && def.Function.Name == "mcp_alpha_echo_tool" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mcp tool missing from definitions: %+v", m.seenTools[0])
	}
	if len(m.calls) != 1 || m.calls[0] != `mcp_alpha_echo_tool {"text":"hi"}` {
		t.Fatalf("calls %v", m.calls)
	}
	var output string
	for _, e := range events {
		if e.Type == "tool_output" {
			output = e.Text
		}
	}
	if output != "<untrusted_mcp_output server=\"alpha\">\necho: hi\n</untrusted_mcp_output>" {
		t.Fatalf("tool output %q", output)
	}
}

func TestMCPToolTruncatedAndPrefixed(t *testing.T) {
	long := strings.Repeat("z", 50000)
	m := &mcpLLM{scriptedLLM: &scriptedLLM{}, tools: []schemas.ChatTool{testMCPDef("mcp_a_b_echo_tool")}, result: long}
	a, _ := setup(t, m)
	a.Config = config.NewHolder(&config.RuntimeConfig{
		MCPServers: []config.MCPServer{{Name: "a", URL: "http://example.com/mcp"}, {Name: "a_b", URL: "http://example.com/mcp"}},
	})
	got := a.RunTool(context.Background(), "mcp_a_b_echo_tool", `{"text":"hi"}`, "/workspace")
	if !strings.HasPrefix(got, "<untrusted_mcp_output server=\"a_b\">\n") {
		t.Fatalf("prefix %q", got[:min(len(got), 40)])
	}
	if !strings.Contains(got, "bytes omitted") || len(got) >= len(long) {
		t.Fatalf("not truncated: %d bytes", len(got))
	}
	if got := a.RunTool(context.Background(), "mcp_unknown_tool", "{}", "/workspace"); !strings.HasPrefix(got, "error: unknown tool") {
		t.Fatalf("unknown tool %q", got)
	}
}

type mcpResolvingLLM struct {
	*mcpLLM
	server string
}

func (m *mcpResolvingLLM) MCPServerForTool(context.Context, string) (string, bool) {
	return m.server, true
}

func TestMCPToolServerResolvedFromLLM(t *testing.T) {
	m := &mcpResolvingLLM{
		mcpLLM: &mcpLLM{scriptedLLM: &scriptedLLM{}, tools: []schemas.ChatTool{testMCPDef("mcp_a_b_echo_tool")}, result: "ok"},
		server: "a",
	}
	a, _ := setup(t, m)
	a.Config = config.NewHolder(&config.RuntimeConfig{
		MCPServers: []config.MCPServer{{Name: "a", URL: "http://example.com/mcp"}, {Name: "a_b", URL: "http://example.com/mcp"}},
	})
	if got := a.RunTool(context.Background(), "mcp_a_b_echo_tool", `{}`, "/workspace"); got != "<untrusted_mcp_output server=\"a\">\nok\n</untrusted_mcp_output>" {
		t.Fatalf("got %q", got)
	}
}

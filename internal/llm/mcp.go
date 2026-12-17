package llm

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

const mcpConnectTimeout = 5 * time.Second

func cloneServers(servers []config.MCPServer) []config.MCPServer {
	if servers == nil {
		return nil
	}
	out := make([]config.MCPServer, len(servers))
	for i, s := range servers {
		out[i] = config.MCPServer{Name: s.Name, URL: s.URL}
		if s.Headers != nil {
			headers := make(map[string]string, len(s.Headers))
			for k, v := range s.Headers {
				headers[k] = v
			}
			out[i].Headers = headers
		}
	}
	return out
}

func mcpClientName(server string) string {
	return "mcp_" + server
}

func mcpToolName(server, tool string) string {
	return "mcp_" + server + "_" + tool
}

func mcpConnectionType(raw string) schemas.MCPConnectionType {
	u, err := url.Parse(raw)
	if err == nil && strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/sse") {
		return schemas.MCPConnectionTypeSSE
	}
	return schemas.MCPConnectionTypeHTTP
}

func mcpClients(servers []config.MCPServer) []*schemas.MCPClientConfig {
	if len(servers) == 0 {
		return nil
	}
	out := make([]*schemas.MCPClientConfig, 0, len(servers))
	for _, s := range servers {
		headers := make(map[string]schemas.SecretVar, len(s.Headers))
		for k, v := range s.Headers {
			headers[k] = *schemas.NewSecretVar(v)
		}
		auth := schemas.MCPAuthTypeNone
		if len(headers) > 0 {
			auth = schemas.MCPAuthTypeHeaders
		}
		out = append(out, &schemas.MCPClientConfig{
			ID:               mcpClientName(s.Name),
			Name:             mcpClientName(s.Name),
			ConnectionType:   mcpConnectionType(s.URL),
			ConnectionString: schemas.NewSecretVar(s.URL),
			AuthType:         auth,
			Headers:          headers,
			ToolsToExecute:   schemas.WhiteList{"*"},
		})
	}
	return out
}

func initBifrost(ctx context.Context, cfg *config.Holder, servers []config.MCPServer) (*bifrost.Bifrost, error) {
	bfCfg := schemas.BifrostConfig{
		Account: &account{cfg: cfg},
		Logger:  bifrost.NewDefaultLogger(schemas.LogLevelWarn),
	}
	clients := mcpClients(servers)
	if len(clients) > 0 {
		bfCfg.MCPConfig = &schemas.MCPConfig{
			ClientConfigs:     clients,
			ToolManagerConfig: &schemas.MCPToolManagerConfig{DisableAutoToolInject: true},
		}
	}
	b, err := bifrost.Init(ctx, bfCfg)
	if err != nil {
		return nil, err
	}
	if len(clients) > 0 {
		connectCtx, cancel := context.WithTimeout(ctx, mcpConnectTimeout)
		b.ConnectConfiguredMCPClients(connectCtx, nil)
		cancel()
	}
	return b, nil
}

func (c *Client) acquire(ctx context.Context) (*bifrost.Bifrost, []config.MCPServer, func(), error) {
	for {
		c.mu.RLock()
		if c.b != nil && reflect.DeepEqual(c.servers, c.cfg.Load().MCPServers) {
			return c.b, c.servers, c.mu.RUnlock, nil
		}
		c.mu.RUnlock()
		if err := c.reload(ctx); err != nil {
			return nil, nil, nil, err
		}
	}
}

func (c *Client) reload(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	servers := cloneServers(c.cfg.Load().MCPServers)
	if c.b != nil && reflect.DeepEqual(c.servers, servers) {
		return nil
	}
	b, err := initBifrost(ctx, c.cfg, servers)
	if err != nil {
		return err
	}
	old := c.b
	c.b = b
	c.servers = servers
	if old != nil {
		old.Shutdown()
	}
	return nil
}

func (c *Client) MCPTools(ctx context.Context) []schemas.ChatTool {
	b, servers, release, err := c.acquire(ctx)
	if err != nil {
		return nil
	}
	defer release()
	tools := b.GetAvailableMCPTools(schemas.NewBifrostContext(ctx, schemas.NoDeadline))
	if len(tools) == 0 {
		return nil
	}
	names := make(map[string]string, len(servers))
	for _, s := range servers {
		names[mcpClientName(s.Name)] = s.Name
	}
	out := make([]schemas.ChatTool, 0, len(tools))
	for _, t := range tools {
		if t.Function == nil || t.Function.Name == "" {
			continue
		}
		client, tool, ok := strings.Cut(t.Function.Name, "-")
		if !ok || tool == "" {
			continue
		}
		server, ok := names[client]
		if !ok {
			continue
		}
		fn := *t.Function
		fn.Name = mcpToolName(server, tool)
		toolDef := t
		toolDef.Function = &fn
		out = append(out, toolDef)
	}
	return out
}

func matchMCPTool(name string, servers []config.MCPServer) (server, tool string, ok bool) {
	sorted := append([]config.MCPServer(nil), servers...)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].Name) > len(sorted[j].Name)
	})
	for _, s := range sorted {
		prefix := "mcp_" + s.Name + "_"
		if len(name) > len(prefix) && strings.HasPrefix(name, prefix) {
			return s.Name, name[len(prefix):], true
		}
	}
	return "", "", false
}

func (c *Client) ExecuteMCPTool(ctx context.Context, name, arguments string) (string, error) {
	b, servers, release, err := c.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	server, tool, ok := matchMCPTool(name, servers)
	if !ok {
		return "", fmt.Errorf("unknown MCP tool %q", name)
	}
	bfName := mcpClientName(server) + "-" + tool
	id, typ := "mcp_call", "function"
	msg, berr := b.ExecuteChatMCPTool(schemas.NewBifrostContext(ctx, schemas.NoDeadline), &schemas.ChatAssistantMessageToolCall{
		ID:   &id,
		Type: &typ,
		Function: schemas.ChatAssistantMessageToolCallFunction{
			Name:      &bfName,
			Arguments: arguments,
		},
	})
	if berr != nil {
		return "", bifrostError(berr)
	}
	return mcpMessageText(msg)
}

func mcpMessageText(msg *schemas.ChatMessage) (string, error) {
	if msg == nil || msg.Content == nil {
		return "", errors.New("empty MCP tool result")
	}
	if msg.Content.ContentStr != nil {
		return *msg.Content.ContentStr, nil
	}
	var b strings.Builder
	for _, block := range msg.Content.ContentBlocks {
		if block.Type != schemas.ChatContentBlockTypeText || block.Text == nil {
			continue
		}
		b.WriteString(*block.Text)
	}
	if b.Len() == 0 {
		return "", errors.New("unsupported MCP tool result content")
	}
	return b.String(), nil
}

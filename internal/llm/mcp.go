package llm

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

const mcpConnectTimeout = 5 * time.Second

var (
	errClientClosed        = errors.New("llm client is closed")
	mcpRequirePublicTarget = true
)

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

func plainSecret(v string) *schemas.SecretVar {
	return &schemas.SecretVar{Val: v, SecretType: schemas.SecretTypePlainText}
}

func mcpClientName(server string) string {
	return "mcp_" + server
}

func mcpToolName(server, tool string) string {
	return "mcp_" + server + "_" + tool
}

func parseMCPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("url must be an http(s) URL")
	}
	if u.User != nil {
		return nil, errors.New("url must not include credentials")
	}
	return u, nil
}

func mcpConnectionType(u *url.URL) schemas.MCPConnectionType {
	if strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/sse") {
		return schemas.MCPConnectionTypeSSE
	}
	return schemas.MCPConnectionTypeHTTP
}

func mcpClients(servers []config.MCPServer) ([]*schemas.MCPClientConfig, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	out := make([]*schemas.MCPClientConfig, 0, len(servers))
	for _, s := range servers {
		u, err := parseMCPURL(s.URL)
		if err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", s.Name, err)
		}
		headers := make(map[string]schemas.SecretVar, len(s.Headers))
		for k, v := range s.Headers {
			headers[k] = *plainSecret(v)
		}
		auth := schemas.MCPAuthTypeNone
		if len(headers) > 0 {
			auth = schemas.MCPAuthTypeHeaders
		}
		out = append(out, &schemas.MCPClientConfig{
			ID:                  mcpClientName(s.Name),
			Name:                mcpClientName(s.Name),
			ConnectionType:      mcpConnectionType(u),
			ConnectionString:    plainSecret(s.URL),
			AuthType:            auth,
			Headers:             headers,
			ToolsToExecute:      schemas.WhiteList{"*"},
			RequirePublicTarget: mcpRequirePublicTarget,
		})
	}
	return out, nil
}

func initBifrost(ctx context.Context, cfg *config.Holder, servers []config.MCPServer) (*bifrost.Bifrost, error) {
	clients, err := mcpClients(servers)
	if err != nil {
		return nil, err
	}
	bfCfg := schemas.BifrostConfig{
		Account: &account{cfg: cfg},
		Logger:  bifrost.NewDefaultLogger(schemas.LogLevelWarn),
	}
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

func (c *Client) acquire() (*bifrost.Bifrost, []config.MCPServer, func(), error) {
	for {
		c.mu.RLock()
		if c.closed {
			c.mu.RUnlock()
			return nil, nil, nil, errClientClosed
		}
		if c.b != nil && reflect.DeepEqual(c.servers, c.cfg.Load().MCPServers) {
			return c.b, c.servers, c.mu.RUnlock, nil
		}
		c.mu.RUnlock()
		if err := c.reload(); err != nil {
			return nil, nil, nil, err
		}
	}
}

func (c *Client) reload() error {
	c.reloadMu.Lock()
	defer c.reloadMu.Unlock()
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	rc := c.cfg.Load()
	servers := cloneServers(rc.MCPServers)
	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		return errClientClosed
	}
	if c.b != nil && reflect.DeepEqual(c.servers, servers) {
		c.mu.RUnlock()
		return nil
	}
	lifeCtx := c.lifeCtx
	c.mu.RUnlock()
	b, err := initBifrost(lifeCtx, c.cfg, servers)
	if err != nil {
		return err
	}
	active, err := b.GetConfiguredProviders()
	if err != nil {
		b.Shutdown()
		return err
	}
	applied := make(map[string]config.Provider, len(active))
	rcNow := c.cfg.Load()
	for _, p := range active {
		if prov, ok := rcNow.Providers[string(p)]; ok {
			applied[string(p)] = cloneProvider(prov)
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		b.Shutdown()
		return errClientClosed
	}
	old := c.b
	c.b = b
	c.servers = servers
	c.applied = applied
	c.mu.Unlock()
	if old != nil {
		old.Shutdown()
	}
	return nil
}

type mcpToolEntry struct {
	def     schemas.ChatTool
	display string
	bfName  string
	server  string
}

func mcpToolEntries(b *bifrost.Bifrost, servers []config.MCPServer, ctx context.Context) []mcpToolEntry {
	if ctx == nil {
		ctx = context.Background()
	}
	tools := b.GetAvailableMCPTools(schemas.NewBifrostContext(ctx, schemas.NoDeadline))
	if len(tools) == 0 {
		return nil
	}
	names := make(map[string]string, len(servers))
	for _, s := range servers {
		names[mcpClientName(s.Name)] = s.Name
	}
	entries := make([]mcpToolEntry, 0, len(tools))
	seen := make(map[string]bool, len(tools))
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
		display := mcpToolName(server, tool)
		if seen[display] {
			display = t.Function.Name
		}
		if seen[display] {
			continue
		}
		seen[display] = true
		entries = append(entries, mcpToolEntry{def: t, display: display, bfName: t.Function.Name, server: server})
	}
	return entries
}

func (c *Client) MCPTools(ctx context.Context) []schemas.ChatTool {
	b, servers, release, err := c.acquire()
	if err != nil {
		return nil
	}
	defer release()
	entries := mcpToolEntries(b, servers, ctx)
	out := make([]schemas.ChatTool, 0, len(entries))
	for _, e := range entries {
		fn := *e.def.Function
		fn.Name = e.display
		tool := e.def
		tool.Function = &fn
		out = append(out, tool)
	}
	// A changed order would undo prompt caching.
	slices.SortStableFunc(out, func(a, b schemas.ChatTool) int { return strings.Compare(a.Function.Name, b.Function.Name) })
	return out
}

func (c *Client) MCPServerForTool(ctx context.Context, name string) (string, bool) {
	b, servers, release, err := c.acquire()
	if err != nil {
		return "", false
	}
	defer release()
	for _, e := range mcpToolEntries(b, servers, ctx) {
		if e.display == name {
			return e.server, true
		}
	}
	return "", false
}

func (c *Client) ExecuteMCPTool(ctx context.Context, name, arguments string) (string, error) {
	b, servers, release, err := c.acquire()
	if err != nil {
		return "", err
	}
	defer release()
	var target *mcpToolEntry
	for _, e := range mcpToolEntries(b, servers, ctx) {
		if e.display == name {
			entry := e
			target = &entry
			break
		}
	}
	if target == nil {
		return "", fmt.Errorf("unknown MCP tool %q", name)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id, typ := "mcp_call", "function"
	bfName := target.bfName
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
	var text string
	if msg.Content.ContentStr != nil {
		text = *msg.Content.ContentStr
	} else {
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
		text = b.String()
	}
	if msg.ChatToolMessage != nil && msg.ChatToolMessage.IsError != nil && *msg.ChatToolMessage.IsError {
		if text == "" {
			text = "MCP tool returned an error"
		}
		return "", errors.New(text)
	}
	return text, nil
}

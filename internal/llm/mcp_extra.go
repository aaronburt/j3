package llm

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

type MCPClientStatus struct {
	Name          string `json:"name"`
	State         string `json:"state"`
	LastFailure   string `json:"last_failure,omitempty"`
	ToolCount     int    `json:"tool_count"`
	ResourceCount int    `json:"resource_count"`
	PromptCount   int    `json:"prompt_count"`
}

type MCPTestResult struct {
	OK            bool     `json:"ok"`
	ToolCount     int      `json:"tool_count"`
	ResourceCount int      `json:"resource_count"`
	Tools         []string `json:"tools,omitempty"`
	Error         string   `json:"error,omitempty"`
}

type MCPResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mime_type,omitempty"`
}

func (c *Client) MCPStatuses(_ context.Context) ([]MCPClientStatus, error) {
	b, servers, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	if len(servers) == 0 {
		return []MCPClientStatus{}, nil
	}

	clients, err := b.GetMCPClients()
	if err != nil {
		return nil, err
	}
	nameByID := make(map[string]string, len(servers))
	for _, s := range servers {
		nameByID[mcpClientName(s.Name)] = s.Name
	}
	out := make([]MCPClientStatus, 0, len(clients))
	for _, cl := range clients {
		if cl.Config == nil {
			continue
		}
		name := nameByID[cl.Config.ID]
		if name == "" {
			name = strings.TrimPrefix(cl.Config.ID, "mcp_")
		}
		st := MCPClientStatus{
			Name:          name,
			State:         string(cl.State),
			ToolCount:     len(cl.Tools),
			ResourceCount: len(cl.Resources),
			PromptCount:   len(cl.Prompts),
		}
		if cl.LastFailure != nil && cl.LastFailure.Message != "" {
			st.LastFailure = cl.LastFailure.Message
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (c *Client) RefreshMCPServer(ctx context.Context, name string) (int, error) {
	b, _, release, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer release()
	if ctx == nil {
		ctx = context.Background()
	}
	rctx, cancel := context.WithTimeout(ctx, mcpConnectTimeout)
	defer cancel()
	return b.RefreshMCPClientTools(rctx, mcpClientName(name))
}

func (c *Client) ReconnectMCPServer(name string) error {
	b, _, release, err := c.acquire()
	if err != nil {
		return err
	}
	defer release()
	return b.ReconnectMCPClient(mcpClientName(name))
}

func (c *Client) TestMCPServer(ctx context.Context, s config.MCPServer) (*MCPTestResult, error) {
	clients, err := mcpClients([]config.MCPServer{s})
	if err != nil {
		return &MCPTestResult{OK: false, Error: err.Error()}, nil
	}
	clientCfg := clients[0]
	b, _, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, mcpConnectTimeout)
	defer cancel()
	disc, err := b.VerifyHeadersConnection(tctx, clientCfg, s.Headers)
	if err != nil {
		return &MCPTestResult{OK: false, Error: err.Error()}, nil
	}
	tools := make([]string, 0, len(disc.Tools))
	for name := range disc.Tools {
		tools = append(tools, name)
	}
	sort.Strings(tools)
	return &MCPTestResult{
		OK:            true,
		ToolCount:     len(tools),
		ResourceCount: len(disc.Resources),
		Tools:         tools,
	}, nil
}

func (c *Client) ListMCPResources(ctx context.Context) ([]MCPResource, error) {
	b, _, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	if ctx == nil {
		ctx = context.Background()
	}
	resources := b.GetAvailableMCPResources(schemas.NewBifrostContext(ctx, schemas.NoDeadline))
	out := make([]MCPResource, 0, len(resources))
	for _, r := range resources {
		out = append(out, MCPResource{
			URI:         r.URI,
			Name:        r.Name,
			Description: r.Description,
			MIMEType:    r.MIMEType,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URI < out[j].URI })
	return out, nil
}

func (c *Client) ReadMCPResource(ctx context.Context, uri string) (string, error) {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return "", errors.New("uri is required")
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return "", err
	}
	defer release()
	if ctx == nil {
		ctx = context.Background()
	}
	res, berr := b.ReadMCPResource(schemas.NewBifrostContext(ctx, schemas.NoDeadline), uri)
	if berr != nil {
		return "", bifrostError(berr)
	}
	if res == nil || len(res.Contents) == 0 {
		return "", errors.New("MCP resource returned empty content")
	}
	var out strings.Builder
	for _, item := range res.Contents {
		if tc, ok := mcpgo.AsTextResourceContents(item); ok && tc.Text != "" {
			if out.Len() > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(tc.Text)
		}
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("MCP resource %q has no readable text content", uri)
	}
	return out.String(), nil
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aaronburt/j3/internal/llm"
)

type MCPResourceToolset interface {
	ListMCPResources(ctx context.Context) ([]llm.MCPResource, error)
	ReadMCPResource(ctx context.Context, uri string) (string, error)
}

var mcpResourceClose = regexp.MustCompile(`(?i)</\s*untrusted_mcp_resource\b[^>]*>`)

func wrapUntrustedMCPResource(uri, text string) string {
	escaped := mcpResourceClose.ReplaceAllString(Truncate(strings.TrimSpace(text)), `<\/untrusted_mcp_resource>`)
	return `<untrusted_mcp_resource source="` + attrEscaper.Replace(uri) + `">` + "\n" + escaped + "\n</untrusted_mcp_resource>"
}

func (a *Agent) hasMCPServers() bool {
	if a.Config == nil {
		return false
	}
	rc := a.Config.Load()
	return rc != nil && len(rc.MCPServers) > 0
}

func mcpListResources(ctx context.Context, a *Agent, _ json.RawMessage, _ string) (string, error) {
	rt, ok := a.LLM.(MCPResourceToolset)
	if !ok {
		return "", errors.New("MCP resources are not available")
	}
	resources, err := rt.ListMCPResources(ctx)
	if err != nil {
		return "", err
	}
	if len(resources) == 0 {
		return "no MCP resources available", nil
	}
	var b strings.Builder
	for i, r := range resources {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "- %s", r.URI)
		if r.Name != "" {
			fmt.Fprintf(&b, " (%s)", r.Name)
		}
		if r.Description != "" {
			fmt.Fprintf(&b, ": %s", r.Description)
		}
	}
	return b.String(), nil
}

func mcpReadResource(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	rt, ok := a.LLM.(MCPResourceToolset)
	if !ok {
		return "", errors.New("MCP resources are not available")
	}
	var args struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.URI) == "" {
		return "", errors.New("uri is required")
	}
	text, err := rt.ReadMCPResource(ctx, args.URI)
	if err != nil {
		return "", err
	}
	return wrapUntrustedMCPResource(args.URI, text), nil
}

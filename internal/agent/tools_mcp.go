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

var mcpOutputClose = regexp.MustCompile(`(?i)</\s*untrusted_mcp_output\b[^>]*>`)

func wrapUntrustedMCPOutput(server, text string) string {
	escaped := mcpOutputClose.ReplaceAllString(Truncate(text), `<\/untrusted_mcp_output>`)
	return `<untrusted_mcp_output server="` + attrEscaper.Replace(server) + `">` + "\n" + escaped + "\n</untrusted_mcp_output>"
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
		return "", mcpError(a, "resource list", err)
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
	return wrapUntrustedMCPResource("resource list", redactSecrets(a.secrets(), b.String())), nil
}

// mcpError wraps an error whose text an MCP server chose.
func mcpError(a *Agent, source string, err error) error {
	return errors.New(wrapUntrustedMCPResource(source, redactSecrets(a.secrets(), err.Error())))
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
		return "", mcpError(a, args.URI, err)
	}
	return wrapUntrustedMCPResource(args.URI, redactSecrets(a.secrets(), text)), nil
}

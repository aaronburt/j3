// Package sshgw is core's client for the optional jammy-ssh container, which
// runs gossh-mcp. The container owns the SSH keys, the pinned host keys and the
// list of logins; core holds only the shared bearer secret. Core still decides
// whether a command may run (classifier and per-host approval) before calling
// Exec. Everything the gateway returns is untrusted: sizes and times are capped
// and nothing it says is followed.
package sshgw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	MaxTimeout    = 600
	maxLogins     = 64
	maxField      = 256
	maxDesc       = 200
	maxStream     = 1 << 20
	maxReply      = 4 << 20
	loginsTTL     = 15 * time.Second
	connectBudget = 15 * time.Second
	graceBudget   = 30 * time.Second
)

type Login struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type Result struct {
	Stdout        string  `json:"stdout"`
	Stderr        string  `json:"stderr"`
	ExitCode      int     `json:"exit_code"`
	Truncated     bool    `json:"truncated"`
	TimedOut      bool    `json:"timed_out"`
	QueuedSeconds float64 `json:"queued_seconds"`
}

// Gateway talks to gossh-mcp over MCP streamable HTTP. A fresh session is used
// per call, so a restarted container never leaves core holding a dead session.
type Gateway struct {
	url    string
	secret string

	mu      sync.Mutex
	logins  []Login
	fetched time.Time
}

func New(url, secret string) *Gateway {
	return &Gateway{url: url, secret: secret}
}

func (g *Gateway) call(ctx context.Context, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	c, err := client.NewStreamableHttpClient(g.url, transport.WithHTTPHeaders(map[string]string{
		"Authorization": "Bearer " + g.secret,
	}))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	ictx, cancel := context.WithTimeout(ctx, connectBudget)
	defer cancel()
	if err := c.Start(ictx); err != nil {
		return nil, fmt.Errorf("ssh gateway unreachable: %w", err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ClientInfo = mcp.Implementation{Name: "jammy-core", Version: "1"}
	// gossh-mcp predates the stateless 2026 revision; pin the classic handshake.
	init.Params.ProtocolVersion = "2025-06-18"
	if _, err := c.Initialize(ictx, init); err != nil {
		return nil, fmt.Errorf("ssh gateway handshake failed: %w", err)
	}
	req := mcp.CallToolRequest{}
	req.Params.Name = tool
	req.Params.Arguments = args
	res, err := c.CallTool(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("ssh gateway call failed: %w", err)
	}
	return res, nil
}

// decode returns the tool's structured result, falling back to the JSON text
// content that MCP servers send alongside it.
func decode(res *mcp.CallToolResult, out any) error {
	if res.IsError {
		msg := "tool error"
		for _, c := range res.Content {
			if t, ok := c.(mcp.TextContent); ok {
				msg = t.Text
				break
			}
		}
		return errors.New(clip(msg, 500))
	}
	var raw []byte
	switch {
	case len(res.RawStructuredContent) > 0:
		raw = res.RawStructuredContent
	case res.StructuredContent != nil:
		b, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return err
		}
		raw = b
	default:
		for _, c := range res.Content {
			if t, ok := c.(mcp.TextContent); ok {
				raw = []byte(t.Text)
				break
			}
		}
	}
	if len(raw) == 0 || len(raw) > maxReply {
		return errors.New("ssh gateway returned an unusable reply")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("ssh gateway returned malformed output: %w", err)
	}
	return nil
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// Logins lists the logins the gateway offers. Results are cached briefly, and
// the last good list is returned if a refresh fails.
func (g *Gateway) Logins(ctx context.Context) ([]Login, error) {
	g.mu.Lock()
	if g.logins != nil && time.Since(g.fetched) < loginsTTL {
		out := append([]Login(nil), g.logins...)
		g.mu.Unlock()
		return out, nil
	}
	g.mu.Unlock()

	res, err := g.call(ctx, "list_logins", map[string]any{})
	var body struct {
		Logins []Login `json:"logins"`
	}
	if err == nil {
		err = decode(res, &body)
	}
	if err != nil {
		return nil, err
	}
	out := make([]Login, 0, len(body.Logins))
	for _, l := range body.Logins {
		if l.Name == "" || len(l.Name) > maxField || len(out) >= maxLogins {
			continue
		}
		out = append(out, Login{Name: l.Name, Description: clip(l.Description, maxDesc)})
	}
	g.mu.Lock()
	g.logins, g.fetched = append([]Login(nil), out...), time.Now()
	g.mu.Unlock()
	return out, nil
}

// HasLogin reports whether the gateway currently offers the named login.
func (g *Gateway) HasLogin(ctx context.Context, name string) (bool, error) {
	logins, err := g.Logins(ctx)
	if err != nil {
		return false, err
	}
	for _, l := range logins {
		if l.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// Exec runs command on a login. A command that exceeds its timeout comes back
// with TimedOut set, not as an error.
func (g *Gateway) Exec(ctx context.Context, login, command string, timeoutSec int) (Result, error) {
	if timeoutSec > MaxTimeout {
		timeoutSec = MaxTimeout
	}
	args := map[string]any{"login": login, "command": command}
	budget := 60 + int(graceBudget/time.Second)
	if timeoutSec > 0 {
		args["timeout_seconds"] = timeoutSec
		budget = timeoutSec + int(graceBudget/time.Second)
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(budget)*time.Second)
	defer cancel()
	res, err := g.call(cctx, "exec", args)
	var out Result
	if err == nil {
		err = decode(res, &out)
	}
	if err != nil {
		return Result{}, err
	}
	if out.TimedOut {
		out.ExitCode = -1
	}
	out.Stdout = clip(out.Stdout, maxStream)
	out.Stderr = clip(out.Stderr, maxStream)
	return out, nil
}

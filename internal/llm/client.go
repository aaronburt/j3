package llm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

type account struct {
	cfg *config.Holder
}

func (a *account) GetConfiguredProviders() ([]schemas.ModelProvider, error) {
	rc := a.cfg.Load()
	names := make([]string, 0, len(rc.Providers))
	for name := range rc.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]schemas.ModelProvider, len(names))
	for i, n := range names {
		out[i] = schemas.ModelProvider(n)
	}
	return out, nil
}

func (a *account) GetKeysForProvider(_ context.Context, p schemas.ModelProvider) ([]schemas.Key, error) {
	prov, ok := a.cfg.Load().Providers[string(p)]
	if !ok {
		return nil, fmt.Errorf("provider %q is not configured", p)
	}
	return []schemas.Key{{
		ID:     string(p),
		Name:   string(p),
		Value:  *schemas.NewSecretVar(prov.APIKey),
		Models: schemas.WhiteList{"*"},
		Weight: 1,
	}}, nil
}

func (a *account) GetConfigForProvider(p schemas.ModelProvider) (*schemas.ProviderConfig, error) {
	prov, ok := a.cfg.Load().Providers[string(p)]
	if !ok {
		return nil, fmt.Errorf("provider %q is not configured", p)
	}
	nc := schemas.DefaultNetworkConfig
	nc.BaseURL = prov.BaseURL
	return &schemas.ProviderConfig{
		NetworkConfig:            nc,
		ConcurrencyAndBufferSize: schemas.DefaultConcurrencyAndBufferSize,
		ProxyConfig:              &schemas.ProxyConfig{Type: schemas.EnvProxy},
	}, nil
}

type Client struct {
	b       *bifrost.Bifrost
	cfg     *config.Holder
	syncMu  sync.Mutex
	applied map[string]config.Provider
}

func New(ctx context.Context, cfg *config.Holder) (*Client, error) {
	b, err := bifrost.Init(ctx, schemas.BifrostConfig{
		Account: &account{cfg: cfg},
		Logger:  bifrost.NewDefaultLogger(schemas.LogLevelWarn),
	})
	if err != nil {
		return nil, err
	}
	c := &Client{b: b, cfg: cfg, applied: map[string]config.Provider{}}
	active, err := b.GetConfiguredProviders()
	if err != nil {
		b.Shutdown()
		return nil, err
	}
	rc := cfg.Load()
	for _, p := range active {
		if prov, ok := rc.Providers[string(p)]; ok {
			c.applied[string(p)] = cloneProvider(prov)
		}
	}
	return c, nil
}

func cloneProvider(p config.Provider) config.Provider {
	p.Models = append([]string(nil), p.Models...)
	return p
}

func sameProvider(a, b config.Provider) bool {
	return a.Name == b.Name && a.APIKey == b.APIKey && a.BaseURL == b.BaseURL &&
		a.InputUSDPerMTok == b.InputUSDPerMTok && a.OutputUSDPerMTok == b.OutputUSDPerMTok &&
		slices.Equal(a.Models, b.Models)
}

func (c *Client) SyncProviders(next *config.RuntimeConfig) error {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if next == nil {
		return errors.New("runtime config is nil")
	}
	for name, prov := range next.Providers {
		if cur, ok := c.applied[name]; ok && sameProvider(cur, prov) {
			continue
		}
		if !schemas.IsKnownProvider(name) {
			continue
		}
		if err := c.b.UpdateProvider(schemas.ModelProvider(name)); err != nil {
			return fmt.Errorf("sync provider %s: %w", name, err)
		}
		c.applied[name] = cloneProvider(prov)
	}
	for name := range c.applied {
		if _, ok := next.Providers[name]; ok {
			continue
		}
		if err := c.b.RemoveProvider(schemas.ModelProvider(name)); err != nil {
			return fmt.Errorf("remove provider %s: %w", name, err)
		}
		delete(c.applied, name)
	}
	return nil
}

func (c *Client) Close() { c.b.Shutdown() }

type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type Turn struct {
	Text      string
	ToolCalls []ToolCall
	TokensIn  int
	TokensOut int
	CostUSD   float64
}

func (t Turn) Message() schemas.ChatMessage {
	msg := schemas.ChatMessage{Role: schemas.ChatMessageRoleAssistant}
	if t.Text != "" {
		text := t.Text
		msg.Content = &schemas.ChatMessageContent{ContentStr: &text}
	}
	if len(t.ToolCalls) > 0 {
		calls := make([]schemas.ChatAssistantMessageToolCall, len(t.ToolCalls))
		for i, tc := range t.ToolCalls {
			id, name, typ := tc.ID, tc.Name, "function"
			calls[i] = schemas.ChatAssistantMessageToolCall{
				Index: uint16(i), ID: &id, Type: &typ,
				Function: schemas.ChatAssistantMessageToolCallFunction{Name: &name, Arguments: tc.Arguments},
			}
		}
		msg.ChatAssistantMessage = &schemas.ChatAssistantMessage{ToolCalls: calls}
	}
	return msg
}

func (c *Client) fallbacks() []schemas.Fallback {
	var out []schemas.Fallback
	for _, f := range c.cfg.Load().Fallbacks {
		provider, model, ok := strings.Cut(f, "/")
		if ok {
			out = append(out, schemas.Fallback{Provider: schemas.ModelProvider(provider), Model: model})
		}
	}
	return out
}

func (c *Client) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (Turn, error) {
	prov, ok := c.cfg.Load().Providers[provider]
	if !ok {
		return Turn{}, fmt.Errorf("provider %q is not configured", provider)
	}
	req := &schemas.BifrostChatRequest{
		Provider:  schemas.ModelProvider(provider),
		Model:     model,
		Input:     msgs,
		Fallbacks: c.fallbacks(),
	}
	if len(tools) > 0 {
		req.Params = &schemas.ChatParameters{Tools: tools}
	}
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	stream, berr := c.b.ChatCompletionStreamRequest(bctx, req)
	if berr != nil {
		return Turn{}, bifrostError(berr)
	}

	var turn Turn
	var text strings.Builder
	calls := map[uint16]*ToolCall{}
	for chunk := range stream {
		if chunk.BifrostError != nil {
			return Turn{}, bifrostError(chunk.BifrostError)
		}
		resp := chunk.BifrostChatResponse
		if resp == nil {
			continue
		}
		if resp.Usage != nil {
			turn.TokensIn = resp.Usage.PromptTokens
			turn.TokensOut = resp.Usage.CompletionTokens
		}
		for _, choice := range resp.Choices {
			delta := choice.ChatStreamResponseChoice
			if delta == nil || delta.Delta == nil {
				continue
			}
			if d := delta.Delta.Content; d != nil && *d != "" {
				text.WriteString(*d)
				onDelta(*d)
			}
			for _, tc := range delta.Delta.ToolCalls {
				acc := calls[tc.Index]
				if acc == nil {
					acc = &ToolCall{}
					calls[tc.Index] = acc
				}
				if tc.ID != nil && *tc.ID != "" {
					acc.ID = *tc.ID
				}
				if tc.Function.Name != nil && *tc.Function.Name != "" {
					acc.Name = *tc.Function.Name
				}
				acc.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Turn{}, err
	}

	turn.Text = text.String()
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, int(i))
	}
	sort.Ints(idx)
	for _, i := range idx {
		tc := calls[uint16(i)]
		if tc.Arguments == "" {
			tc.Arguments = "{}"
		}
		turn.ToolCalls = append(turn.ToolCalls, *tc)
	}
	turn.CostUSD = float64(turn.TokensIn)*prov.InputUSDPerMTok/1e6 + float64(turn.TokensOut)*prov.OutputUSDPerMTok/1e6
	return turn, nil
}

func bifrostError(e *schemas.BifrostError) error {
	if e == nil {
		return nil
	}
	if e.Error != nil && e.Error.Message != "" {
		return errors.New(e.Error.Message)
	}
	return errors.New("llm request failed")
}

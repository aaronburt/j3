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
	mu         sync.RWMutex
	reloadMu   sync.Mutex
	b          *bifrost.Bifrost
	cfg        *config.Holder
	servers    []config.MCPServer
	lifeCtx    context.Context
	cancel     context.CancelFunc
	closed     bool
	syncMu     sync.Mutex
	applied    map[string]config.Provider
	limitMu    sync.Mutex
	limits     map[string]contextLimitEntry
	modelCache map[string]providerModelsEntry
	countCache map[string]tokenCountErrEntry
}

func New(ctx context.Context, cfg *config.Holder) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lifeCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	schemas.SetCapabilityResolver(claudeCapabilities)
	servers := cloneServers(cfg.Load().MCPServers)
	b, err := initBifrost(lifeCtx, cfg, servers)
	if err != nil {
		cancel()
		return nil, err
	}
	c := &Client{b: b, cfg: cfg, servers: servers, lifeCtx: lifeCtx, cancel: cancel, applied: map[string]config.Provider{}}
	active, err := b.GetConfiguredProviders()
	if err != nil {
		cancel()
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
		slices.Equal(a.Models, b.Models)
}

func (c *Client) SyncProviders(next *config.RuntimeConfig) error {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if next == nil {
		return errors.New("runtime config is nil")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.b == nil {
		return errors.New("llm client is closed")
	}
	changed := false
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
		changed = true
	}
	for name := range c.applied {
		if _, ok := next.Providers[name]; ok {
			continue
		}
		if err := c.b.RemoveProvider(schemas.ModelProvider(name)); err != nil {
			return fmt.Errorf("remove provider %s: %w", name, err)
		}
		delete(c.applied, name)
		changed = true
	}
	if changed {
		c.limitMu.Lock()
		c.limits = nil
		c.modelCache = nil
		c.countCache = nil
		c.limitMu.Unlock()
	}
	return nil
}

func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	cancel := c.cancel
	old := c.b
	c.b = nil
	c.servers = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if old != nil {
		old.Shutdown()
	}
}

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

func cost(rc *config.RuntimeConfig, provider, model string, in, out int) float64 {
	p, ok := rc.Prices[provider+"/"+model]
	if !ok {
		return 0
	}
	return float64(in)*p.InUSDPerMTok/1e6 + float64(out)*p.OutUSDPerMTok/1e6
}

func (c *Client) resolveCost(provider, model string, in, out int) float64 {
	rc := c.cfg.Load()
	if _, ok := rc.Prices[provider+"/"+model]; ok {
		return cost(rc, provider, model, in, out)
	}
	if p, ok := c.lookupModelPrice(provider, model); ok {
		return float64(in)*p.InUSDPerMTok/1e6 + float64(out)*p.OutUSDPerMTok/1e6
	}
	return 0
}

func (c *Client) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (Turn, error) {
	return c.streamTurn(ctx, provider, model, "", msgs, tools, onDelta)
}

func (c *Client) StreamTurnWithReasoning(ctx context.Context, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (Turn, error) {
	return c.streamTurn(ctx, provider, model, reasoning, msgs, tools, onDelta)
}

func (c *Client) streamTurn(ctx context.Context, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (Turn, error) {
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
		return Turn{}, fmt.Errorf("provider %q is not configured", provider)
	}
	if provider == anthropicProvider {
		reasoning = claudeReasoning(model, reasoning, len(tools) > 0)
		if len(tools) > 0 {
			msgs = claudePrompt(msgs)
		}
	}
	req := &schemas.BifrostChatRequest{
		Provider:  schemas.ModelProvider(provider),
		Model:     model,
		Input:     msgs,
		Fallbacks: c.fallbacks(),
	}
	if len(tools) > 0 || reasoning != "" {
		req.Params = &schemas.ChatParameters{}
		if len(tools) > 0 {
			req.Params.Tools = tools
		}
		if reasoning != "" {
			req.Params.Reasoning = &schemas.ChatReasoning{Effort: &reasoning}
		}
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return Turn{}, err
	}
	defer release()
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	bctx := schemas.NewBifrostContext(streamCtx, schemas.NoDeadline)
	stream, berr := b.ChatCompletionStreamRequest(bctx, req)
	if berr != nil {
		return Turn{}, bifrostError(berr)
	}

	var turn Turn
	var usage *schemas.BifrostLLMUsage
	servedProvider, servedModel := provider, model
	var text strings.Builder
	calls := map[uint16]*ToolCall{}
	var refused error
	for chunk := range stream {
		if chunk.BifrostError != nil {
			err := bifrostError(chunk.BifrostError)
			cancelStream()
			for range stream {
			}
			return Turn{}, err
		}
		resp := chunk.BifrostChatResponse
		if resp == nil {
			continue
		}
		if p := resp.ExtraFields.RoutingInfo.Provider; p != "" {
			servedProvider = string(p)
		}
		if resp.Model != "" {
			servedModel = resp.Model
		} else if m := resp.ExtraFields.RoutingInfo.Model; m != "" {
			servedModel = m
		}
		if resp.Usage != nil {
			turn.TokensIn = resp.Usage.PromptTokens
			turn.TokensOut = resp.Usage.CompletionTokens
			usage = resp.Usage
		}
		for _, choice := range resp.Choices {
			if choice.FinishReason != nil && *choice.FinishReason == "refusal" {
				refused = refusalError(choice.StopDetails)
			}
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
	if refused != nil {
		return Turn{}, refused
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
	turn.CostUSD = c.usageCost(servedProvider, servedModel, usage)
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

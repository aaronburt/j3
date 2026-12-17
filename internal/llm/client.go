package llm

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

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
	b   *bifrost.Bifrost
	cfg *config.Holder
}

func New(ctx context.Context, cfg *config.Holder) (*Client, error) {
	b, err := bifrost.Init(ctx, schemas.BifrostConfig{
		Account: &account{cfg: cfg},
		Logger:  bifrost.NewDefaultLogger(schemas.LogLevelWarn),
	})
	if err != nil {
		return nil, err
	}
	return &Client{b: b, cfg: cfg}, nil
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

func cost(rc *config.RuntimeConfig, provider, model string, in, out int) float64 {
	p, ok := rc.Prices[provider+"/"+model]
	if !ok {
		return 0
	}
	return float64(in)*p.InUSDPerMTok/1e6 + float64(out)*p.OutUSDPerMTok/1e6
}

func (c *Client) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (Turn, error) {
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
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
	var reportedCost float64
	servedProvider, servedModel := provider, model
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
			if resp.Usage.Cost != nil && resp.Usage.Cost.TotalCost > 0 {
				reportedCost = resp.Usage.Cost.TotalCost
			}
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
	if reportedCost > 0 {
		turn.CostUSD = reportedCost
	} else {
		turn.CostUSD = cost(c.cfg.Load(), servedProvider, servedModel, turn.TokensIn, turn.TokensOut)
	}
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

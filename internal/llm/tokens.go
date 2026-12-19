package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
)

const (
	countTokensTimeout    = 5 * time.Second
	countTokensFailureTTL = 30 * time.Minute
)

type tokenCountErrEntry struct {
	err     error
	expires time.Time
}

func tokenCountFromResponse(resp *schemas.BifrostCountTokensResponse) (int, error) {
	if resp == nil {
		return 0, errors.New("empty token count response")
	}
	if resp.InputTokens > 0 {
		return resp.InputTokens, nil
	}
	if resp.TotalTokens != nil && *resp.TotalTokens > 0 {
		return *resp.TotalTokens, nil
	}
	return 0, errors.New("provider returned zero tokens")
}

func (c *Client) CountTokens(ctx context.Context, provider, model string, msgs []schemas.ChatMessage) (int, error) {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if provider == "" || model == "" {
		return 0, errors.New("provider and model are required")
	}
	if len(msgs) == 0 {
		return 0, nil
	}
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
		return 0, fmt.Errorf("provider %q is not configured", provider)
	}
	cacheKey := provider + "\x00" + model
	now := time.Now()
	c.limitMu.Lock()
	if cached, ok := c.countCache[cacheKey]; ok && now.Before(cached.expires) {
		c.limitMu.Unlock()
		return 0, cached.err
	}
	c.limitMu.Unlock()

	chatReq := &schemas.BifrostChatRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input:    msgs,
	}
	respReq := chatReq.ToResponsesRequest()
	if respReq == nil || len(respReq.Input) == 0 {
		return 0, errors.New("could not convert messages for token counting")
	}

	b, _, release, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer release()

	tctx, cancel := context.WithTimeout(ctx, countTokensTimeout)
	defer cancel()
	bctx := schemas.NewBifrostContext(tctx, schemas.NoDeadline)
	resp, berr := b.CountTokensRequest(bctx, respReq)
	if berr != nil {
		err := bifrostError(berr)
		c.rememberTokenCountErr(cacheKey, err)
		return 0, err
	}
	n, err := tokenCountFromResponse(resp)
	if err != nil {
		c.rememberTokenCountErr(cacheKey, err)
		return 0, err
	}
	return n, nil
}

func (c *Client) rememberTokenCountErr(key string, err error) {
	c.limitMu.Lock()
	if c.countCache == nil {
		c.countCache = make(map[string]tokenCountErrEntry)
	}
	c.countCache[key] = tokenCountErrEntry{err: err, expires: time.Now().Add(countTokensFailureTTL)}
	c.limitMu.Unlock()
}

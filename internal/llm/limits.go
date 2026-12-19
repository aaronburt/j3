package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
)

const (
	contextLimitTTL        = time.Hour
	contextLimitFailureTTL = 5 * time.Minute
	contextLimitTimeout    = 10 * time.Second
)

type contextLimitEntry struct {
	limit   int
	err     error
	expires time.Time
}

type rawModelLimit struct {
	ID             string `json:"id"`
	Alias          string `json:"alias"`
	CanonicalSlug  string `json:"canonical_slug"`
	ContextLength  int    `json:"context_length"`
	ContextWindow  int    `json:"context_window"`
	MaxInputTokens int    `json:"max_input_tokens"`
	Limit          *struct {
		Context int `json:"context"`
		Input   int `json:"input"`
		Prompt  int `json:"prompt"`
	} `json:"limit"`
	TopProvider *struct {
		ContextLength int `json:"context_length"`
	} `json:"top_provider"`
}

func modelNameMatches(candidate, model string) bool {
	candidate = strings.TrimSpace(candidate)
	model = strings.TrimSpace(model)
	if candidate == "" || model == "" {
		return false
	}
	if strings.EqualFold(candidate, model) {
		return true
	}
	base := func(value string) string {
		if i := strings.LastIndex(value, "/"); i >= 0 {
			return value[i+1:]
		}
		return value
	}
	return strings.EqualFold(base(candidate), base(model))
}

func rawEntryLimit(entry rawModelLimit) int {
	for _, value := range []int{entry.ContextLength, entry.ContextWindow, entry.MaxInputTokens} {
		if value > 0 {
			return value
		}
	}
	if entry.Limit != nil {
		for _, value := range []int{entry.Limit.Context, entry.Limit.Input, entry.Limit.Prompt} {
			if value > 0 {
				return value
			}
		}
	}
	if entry.TopProvider != nil && entry.TopProvider.ContextLength > 0 {
		return entry.TopProvider.ContextLength
	}
	return 0
}

func findRawLimit(entries []rawModelLimit, model string) int {
	for _, entry := range entries {
		if !modelNameMatches(entry.ID, model) && !modelNameMatches(entry.Alias, model) && !modelNameMatches(entry.CanonicalSlug, model) {
			continue
		}
		if limit := rawEntryLimit(entry); limit > 0 {
			return limit
		}
	}
	return 0
}

func collectRawModelEntries(value any, out *[]rawModelLimit) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			collectRawModelEntries(item, out)
		}
	case map[string]any:
		for _, key := range []string{"data", "models"} {
			if nested, ok := v[key]; ok {
				collectRawModelEntries(nested, out)
			}
		}
		hasIdentity := false
		for _, key := range []string{"id", "alias", "canonical_slug"} {
			if text, ok := v[key].(string); ok && text != "" {
				hasIdentity = true
				break
			}
		}
		if !hasIdentity {
			return
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return
		}
		var entry rawModelLimit
		if json.Unmarshal(encoded, &entry) == nil {
			*out = append(*out, entry)
		}
	}
}

func decodeRawModelEntries(raw any) []rawModelLimit {
	if raw == nil {
		return nil
	}
	var data []byte
	switch value := raw.(type) {
	case string:
		data = []byte(value)
	case []byte:
		data = value
	default:
		encoded, err := json.Marshal(raw)
		if err != nil {
			return nil
		}
		data = encoded
	}
	if len(data) == 0 {
		return nil
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil
	}
	var entries []rawModelLimit
	collectRawModelEntries(root, &entries)
	return entries
}

func rawContextLimit(raw any, model string) int {
	return findRawLimit(decodeRawModelEntries(raw), model)
}

func contextLimitFromResponse(resp *schemas.BifrostListModelsResponse, model string) int {
	if resp == nil {
		return 0
	}
	for _, entry := range resp.Data {
		alias := ""
		if entry.Alias != nil {
			alias = *entry.Alias
		}
		if !modelNameMatches(entry.ID, model) && !modelNameMatches(alias, model) {
			continue
		}
		if entry.ContextLength != nil && *entry.ContextLength > 0 {
			return *entry.ContextLength
		}
		if entry.MaxInputTokens != nil && *entry.MaxInputTokens > 0 {
			return *entry.MaxInputTokens
		}
		if entry.TopProvider != nil && entry.TopProvider.ContextLength != nil && *entry.TopProvider.ContextLength > 0 {
			return *entry.TopProvider.ContextLength
		}
	}
	return rawContextLimit(resp.ExtraFields.RawResponse, model)
}

func (c *Client) ModelContextLimit(ctx context.Context, provider, model string) (int, error) {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if provider == "" || model == "" {
		return 0, errors.New("provider and model are required")
	}
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
		return 0, fmt.Errorf("provider %q is not configured", provider)
	}
	cacheKey := provider + "\x00" + model
	now := time.Now()
	c.limitMu.Lock()
	if cached, ok := c.limits[cacheKey]; ok && now.Before(cached.expires) {
		c.limitMu.Unlock()
		if cached.err != nil {
			return 0, cached.err
		}
		return cached.limit, nil
	}
	c.limitMu.Unlock()
	if limit, ok := c.lookupCachedContextLimit(provider, model); ok {
		c.rememberLimit(cacheKey, limit, nil, contextLimitTTL)
		return limit, nil
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer release()
	lctx, cancel := context.WithTimeout(ctx, contextLimitTimeout)
	defer cancel()
	bctx := schemas.NewBifrostContext(lctx, schemas.NoDeadline)
	bctx.SetValue(schemas.BifrostContextKeyAllowPerRequestRawOverride, true)
	bctx.SetValue(schemas.BifrostContextKeySendBackRawResponse, true)
	resp, berr := b.ListModelsRequest(bctx, &schemas.BifrostListModelsRequest{
		Provider: schemas.ModelProvider(provider),
		PageSize: 1000,
	})
	if berr != nil {
		return 0, c.rememberLimit(cacheKey, 0, bifrostError(berr), contextLimitFailureTTL)
	}
	limit := contextLimitFromResponse(resp, model)
	if limit <= 0 {
		err := fmt.Errorf("context limit unavailable for %s/%s", provider, model)
		return 0, c.rememberLimit(cacheKey, 0, err, contextLimitFailureTTL)
	}
	c.rememberLimit(cacheKey, limit, nil, contextLimitTTL)
	return limit, nil
}

func (c *Client) rememberLimit(key string, limit int, err error, ttl time.Duration) error {
	c.limitMu.Lock()
	if c.limits == nil {
		c.limits = make(map[string]contextLimitEntry)
	}
	c.limits[key] = contextLimitEntry{limit: limit, err: err, expires: time.Now().Add(ttl)}
	c.limitMu.Unlock()
	return err
}

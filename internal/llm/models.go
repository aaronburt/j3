package llm

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
)

const (
	listModelsTTL        = time.Hour
	listModelsFailureTTL = 5 * time.Minute
	listModelsTimeout    = 15 * time.Second
	maxListModelPages    = 10
)

type ProviderModel struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	ContextLength int    `json:"context_length,omitempty"`
	OwnedBy       string `json:"owned_by,omitempty"`
	Deprecated    bool   `json:"deprecated,omitempty"`
}

type providerModelsEntry struct {
	models  []ProviderModel
	err     error
	expires time.Time
}

func cloneProviderModels(in []ProviderModel) []ProviderModel {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProviderModel, len(in))
	copy(out, in)
	return out
}

func mergeProviderModels(dst map[string]ProviderModel, resp *schemas.BifrostListModelsResponse) {
	if resp == nil {
		return
	}
	for _, entry := range resp.Data {
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			continue
		}
		pm := ProviderModel{
			ID:         id,
			Deprecated: entry.IsDeprecated,
		}
		if entry.Name != nil {
			pm.Name = strings.TrimSpace(*entry.Name)
		}
		if entry.OwnedBy != nil {
			pm.OwnedBy = strings.TrimSpace(*entry.OwnedBy)
		}
		if entry.ContextLength != nil && *entry.ContextLength > 0 {
			pm.ContextLength = *entry.ContextLength
		} else if entry.MaxInputTokens != nil && *entry.MaxInputTokens > 0 {
			pm.ContextLength = *entry.MaxInputTokens
		} else if entry.TopProvider != nil && entry.TopProvider.ContextLength != nil && *entry.TopProvider.ContextLength > 0 {
			pm.ContextLength = *entry.TopProvider.ContextLength
		}
		if _, exists := dst[id]; !exists {
			dst[id] = pm
		}
	}
}

func (c *Client) ListProviderModels(ctx context.Context, provider string, refresh bool) ([]ProviderModel, error) {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return nil, errors.New("provider is required")
	}
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
		return nil, fmt.Errorf("provider %q is not configured", provider)
	}
	if !refresh {
		now := time.Now()
		c.limitMu.Lock()
		if cached, ok := c.modelCache[provider]; ok && now.Before(cached.expires) {
			c.limitMu.Unlock()
			if cached.err != nil {
				return nil, cached.err
			}
			return cloneProviderModels(cached.models), nil
		}
		c.limitMu.Unlock()
	}

	b, _, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()

	lctx, cancel := context.WithTimeout(ctx, listModelsTimeout)
	defer cancel()
	bctx := schemas.NewBifrostContext(lctx, schemas.NoDeadline)

	seen := make(map[string]ProviderModel)
	seenTokens := make(map[string]struct{})
	pageToken := ""
	for page := 0; page < maxListModelPages; page++ {
		resp, berr := b.ListModelsRequest(bctx, &schemas.BifrostListModelsRequest{
			Provider:   schemas.ModelProvider(provider),
			PageSize:   1000,
			PageToken:  pageToken,
			Unfiltered: true,
		})
		if berr != nil {
			err := bifrostError(berr)
			c.rememberModels(provider, nil, err, listModelsFailureTTL)
			return nil, err
		}
		mergeProviderModels(seen, resp)
		if resp == nil || resp.NextPageToken == "" {
			break
		}
		if _, dup := seenTokens[resp.NextPageToken]; dup {
			break
		}
		seenTokens[resp.NextPageToken] = struct{}{}
		pageToken = resp.NextPageToken
	}

	out := make([]ProviderModel, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	c.rememberModels(provider, out, nil, listModelsTTL)
	return cloneProviderModels(out), nil
}

func (c *Client) rememberModels(provider string, models []ProviderModel, err error, ttl time.Duration) {
	c.limitMu.Lock()
	if c.modelCache == nil {
		c.modelCache = make(map[string]providerModelsEntry)
	}
	c.modelCache[provider] = providerModelsEntry{
		models:  cloneProviderModels(models),
		err:     err,
		expires: time.Now().Add(ttl),
	}
	c.limitMu.Unlock()
}

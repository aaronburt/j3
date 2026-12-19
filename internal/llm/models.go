package llm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

const (
	listModelsTTL        = time.Hour
	listModelsFailureTTL = 5 * time.Minute
	listModelsTimeout    = 15 * time.Second
	maxListModelPages    = 10
)

type ProviderModel struct {
	ID                string   `json:"id"`
	Name              string   `json:"name,omitempty"`
	ContextLength     int      `json:"context_length,omitempty"`
	MaxOutputTokens   int      `json:"max_output_tokens,omitempty"`
	OwnedBy           string   `json:"owned_by,omitempty"`
	Deprecated        bool     `json:"deprecated,omitempty"`
	ShutdownDate      string   `json:"shutdown_date,omitempty"`
	InputModalities   []string `json:"input_modalities,omitempty"`
	OutputModalities  []string `json:"output_modalities,omitempty"`
	SupportsReasoning bool     `json:"supports_reasoning,omitempty"`
	ReasoningEfforts  []string `json:"reasoning_efforts,omitempty"`
	InUSDPerMTok      float64  `json:"in_usd_per_mtok,omitempty"`
	OutUSDPerMTok     float64  `json:"out_usd_per_mtok,omitempty"`
}

type providerModelsEntry struct {
	models  []ProviderModel
	err     error
	expires time.Time
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneProviderModels(in []ProviderModel) []ProviderModel {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProviderModel, len(in))
	for i, m := range in {
		m.InputModalities = cloneStrings(m.InputModalities)
		m.OutputModalities = cloneStrings(m.OutputModalities)
		m.ReasoningEfforts = cloneStrings(m.ReasoningEfforts)
		out[i] = m
	}
	return out
}

func parsePricePerMTok(raw *string) (float64, bool) {
	if raw == nil {
		return 0, false
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v * 1e6, true
}

func normalizeModalities(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, m := range in {
		v := strings.ToLower(strings.TrimSpace(m))
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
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
		if _, exists := dst[id]; exists {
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
		if entry.ShutdownDate != nil {
			pm.ShutdownDate = strings.TrimSpace(*entry.ShutdownDate)
		}
		if entry.ContextLength != nil && *entry.ContextLength > 0 {
			pm.ContextLength = *entry.ContextLength
		} else if entry.MaxInputTokens != nil && *entry.MaxInputTokens > 0 {
			pm.ContextLength = *entry.MaxInputTokens
		} else if entry.TopProvider != nil && entry.TopProvider.ContextLength != nil && *entry.TopProvider.ContextLength > 0 {
			pm.ContextLength = *entry.TopProvider.ContextLength
		}
		if entry.MaxOutputTokens != nil && *entry.MaxOutputTokens > 0 {
			pm.MaxOutputTokens = *entry.MaxOutputTokens
		} else if entry.TopProvider != nil && entry.TopProvider.MaxCompletionTokens != nil && *entry.TopProvider.MaxCompletionTokens > 0 {
			pm.MaxOutputTokens = *entry.TopProvider.MaxCompletionTokens
		}
		if entry.Architecture != nil {
			pm.InputModalities = normalizeModalities(entry.Architecture.InputModalities)
			pm.OutputModalities = normalizeModalities(entry.Architecture.OutputModalities)
		}
		if entry.Reasoning != nil {
			pm.SupportsReasoning = true
			pm.ReasoningEfforts = cloneStrings(entry.Reasoning.SupportedEfforts)
		}
		if entry.Pricing != nil {
			if in, ok := parsePricePerMTok(entry.Pricing.Prompt); ok {
				pm.InUSDPerMTok = in
			}
			if out, ok := parsePricePerMTok(entry.Pricing.Completion); ok {
				pm.OutUSDPerMTok = out
			}
		}
		dst[id] = pm
	}
}

func (c *Client) lookupModelPrice(provider, model string) (config.Price, bool) {
	now := time.Now()
	c.limitMu.Lock()
	entry, ok := c.modelCache[provider]
	c.limitMu.Unlock()
	if !ok || !now.Before(entry.expires) || entry.err != nil {
		return config.Price{}, false
	}
	for _, m := range entry.models {
		if !modelNameMatches(m.ID, model) {
			continue
		}
		if m.InUSDPerMTok > 0 || m.OutUSDPerMTok > 0 {
			return config.Price{InUSDPerMTok: m.InUSDPerMTok, OutUSDPerMTok: m.OutUSDPerMTok}, true
		}
	}
	return config.Price{}, false
}

func (c *Client) lookupCachedContextLimit(provider, model string) (int, bool) {
	now := time.Now()
	c.limitMu.Lock()
	entry, ok := c.modelCache[provider]
	c.limitMu.Unlock()
	if !ok || !now.Before(entry.expires) || entry.err != nil {
		return 0, false
	}
	for _, m := range entry.models {
		if modelNameMatches(m.ID, model) && m.ContextLength > 0 {
			return m.ContextLength, true
		}
	}
	return 0, false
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

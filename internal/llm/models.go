package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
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

func normalizeModality(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return ""
	}
	if kind, _, ok := strings.Cut(v, "/"); ok {
		switch kind {
		case "image", "audio", "video", "text":
			return kind
		case "application":
			if strings.HasPrefix(v, "application/pdf") {
				return "pdf"
			}
			return "file"
		}
	}
	return v
}

func normalizeModalities(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, m := range in {
		v := normalizeModality(m)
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

type rawModelMetadata struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	OwnedBy         string `json:"owned_by"`
	ContextLength   int    `json:"context_length"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	Modalities      *struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Capabilities *struct {
		Reasoning *struct {
			Supported bool     `json:"supported"`
			Effort    []string `json:"effort"`
		} `json:"reasoning"`
	} `json:"capabilities"`
	Limit *struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Cost *struct {
		Text *struct {
			Input *struct {
				Price float64 `json:"price"`
			} `json:"input"`
			Output *struct {
				Price float64 `json:"price"`
			} `json:"output"`
		} `json:"text"`
	} `json:"cost"`
}

func collectRawModelMetadata(value any, out map[string]rawModelMetadata) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			collectRawModelMetadata(item, out)
		}
	case map[string]any:
		for _, key := range []string{"data", "models"} {
			if nested, ok := v[key]; ok {
				collectRawModelMetadata(nested, out)
			}
		}
		id, ok := v["id"].(string)
		if !ok || strings.TrimSpace(id) == "" {
			return
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return
		}
		var meta rawModelMetadata
		if json.Unmarshal(encoded, &meta) == nil && strings.TrimSpace(meta.ID) != "" {
			out[strings.ToLower(strings.TrimSpace(meta.ID))] = meta
		}
	}
}

func decodeRawModelMetadata(raw any, provider string) map[string]rawModelMetadata {
	out := map[string]rawModelMetadata{}
	if raw == nil {
		return out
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
			return out
		}
		data = encoded
	}
	if len(data) == 0 {
		return out
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return out
	}
	collected := map[string]rawModelMetadata{}
	collectRawModelMetadata(root, collected)
	for _, meta := range collected {
		id := config.NormalizeModelID(provider, meta.ID)
		if id == "" {
			continue
		}
		out[strings.ToLower(id)] = meta
	}
	return out
}

func applyRawModelMetadata(pm *ProviderModel, meta rawModelMetadata) {
	if pm.Name == "" {
		pm.Name = strings.TrimSpace(meta.Name)
	}
	if pm.OwnedBy == "" {
		pm.OwnedBy = strings.TrimSpace(meta.OwnedBy)
	}
	if pm.ContextLength <= 0 {
		if meta.Limit != nil && meta.Limit.Context > 0 {
			pm.ContextLength = meta.Limit.Context
		} else if meta.ContextLength > 0 {
			pm.ContextLength = meta.ContextLength
		}
	}
	if pm.MaxOutputTokens <= 0 {
		if meta.Limit != nil && meta.Limit.Output > 0 {
			pm.MaxOutputTokens = meta.Limit.Output
		} else if meta.MaxOutputTokens > 0 {
			pm.MaxOutputTokens = meta.MaxOutputTokens
		}
	}
	if len(pm.InputModalities) == 0 && meta.Modalities != nil {
		pm.InputModalities = normalizeModalities(meta.Modalities.Input)
	}
	if len(pm.OutputModalities) == 0 && meta.Modalities != nil {
		pm.OutputModalities = normalizeModalities(meta.Modalities.Output)
	}
	if !pm.SupportsReasoning && meta.Capabilities != nil && meta.Capabilities.Reasoning != nil && meta.Capabilities.Reasoning.Supported {
		pm.SupportsReasoning = true
		pm.ReasoningEfforts = normalizeModalities(meta.Capabilities.Reasoning.Effort)
	}
	if meta.Cost != nil && meta.Cost.Text != nil {
		if pm.InUSDPerMTok <= 0 && meta.Cost.Text.Input != nil && meta.Cost.Text.Input.Price > 0 {
			pm.InUSDPerMTok = meta.Cost.Text.Input.Price
		}
		if pm.OutUSDPerMTok <= 0 && meta.Cost.Text.Output != nil && meta.Cost.Text.Output.Price > 0 {
			pm.OutUSDPerMTok = meta.Cost.Text.Output.Price
		}
	}
}

func mergeProviderModels(provider string, dst map[string]ProviderModel, resp *schemas.BifrostListModelsResponse) {
	if resp == nil {
		return
	}
	rawMeta := decodeRawModelMetadata(resp.ExtraFields.RawResponse, provider)
	for _, entry := range resp.Data {
		id := config.NormalizeModelID(provider, entry.ID)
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
		if meta, ok := rawMeta[strings.ToLower(id)]; ok {
			applyRawModelMetadata(&pm, meta)
		}
		if provider == anthropicProvider {
			applyClaudeMetadata(&pm, entry.ProviderExtra)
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

// ModelSupportsReasoning reports whether the provider's model list says the
// model supports reasoning. Unknown models and lookup failures report false.
func (c *Client) ModelSupportsReasoning(ctx context.Context, provider, model string) bool {
	models, err := c.ListProviderModels(ctx, provider, false)
	if err != nil {
		return false
	}
	for _, m := range models {
		if modelNameMatches(m.ID, model) {
			return m.SupportsReasoning
		}
	}
	return false
}

// effortLadder is every reasoning level that providers name, lowest first.
var effortLadder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// TopReasoningEffort returns the highest reasoning level the model offers, or
// "" when the provider's model list does not say that it reasons.
func (c *Client) TopReasoningEffort(ctx context.Context, provider, model string) string {
	models, err := c.ListProviderModels(ctx, provider, false)
	if err != nil {
		return ""
	}
	for _, m := range models {
		if modelNameMatches(m.ID, model) {
			return topEffort(m)
		}
	}
	return ""
}

func topEffort(m ProviderModel) string {
	if !m.SupportsReasoning {
		return ""
	}
	for _, level := range slices.Backward(effortLadder) {
		if slices.ContainsFunc(m.ReasoningEfforts, func(e string) bool { return strings.EqualFold(e, level) }) {
			return level
		}
	}
	if len(m.ReasoningEfforts) > 0 {
		return ""
	}
	// It reasons, but the list does not say how far: every provider takes high.
	return "high"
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
	bctx.SetValue(schemas.BifrostContextKeyAllowPerRequestRawOverride, true)
	bctx.SetValue(schemas.BifrostContextKeySendBackRawResponse, true)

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
		mergeProviderModels(provider, seen, resp)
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

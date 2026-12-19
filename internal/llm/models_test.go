package llm

import (
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

func strPtr(s string) *string { return &s }

func TestMergeProviderModels(t *testing.T) {
	ctxLen := 128000
	maxOut := 16384
	resp := &schemas.BifrostListModelsResponse{
		Data: []schemas.Model{
			{
				ID:              "gpt-4o",
				Name:            strPtr("GPT-4o"),
				OwnedBy:         strPtr("openai"),
				ContextLength:   &ctxLen,
				MaxOutputTokens: &maxOut,
				IsDeprecated:    true,
				ShutdownDate:    strPtr("2027-01-15"),
				Architecture: &schemas.Architecture{
					InputModalities:  []string{"Text", "image", "IMAGE"},
					OutputModalities: []string{"text"},
				},
				Reasoning: &schemas.ModelReasoning{
					SupportedEfforts: []string{"low", "medium", "high"},
				},
				Pricing: &schemas.Pricing{
					Prompt:     strPtr("0.0000025"),
					Completion: strPtr("0.000010"),
				},
			},
			{ID: "gpt-4o"}, // duplicate ignored
			{ID: "  "},     // blank ignored
			{
				ID:      "bad-price",
				Pricing: &schemas.Pricing{Prompt: strPtr("-1"), Completion: strPtr("nope")},
			},
		},
	}
	dst := map[string]ProviderModel{}
	mergeProviderModels(dst, resp)
	if len(dst) != 2 {
		t.Fatalf("expected 2 models, got %+v", dst)
	}
	got := dst["gpt-4o"]
	if got.Name != "GPT-4o" || got.OwnedBy != "openai" || got.ContextLength != 128000 || got.MaxOutputTokens != 16384 || !got.Deprecated || got.ShutdownDate != "2027-01-15" {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if len(got.InputModalities) != 2 || got.InputModalities[0] != "text" || got.InputModalities[1] != "image" {
		t.Fatalf("unexpected input modalities: %+v", got.InputModalities)
	}
	if !got.SupportsReasoning || len(got.ReasoningEfforts) != 3 {
		t.Fatalf("unexpected reasoning metadata: %+v", got)
	}
	if got.InUSDPerMTok != 2.5 || got.OutUSDPerMTok != 10 {
		t.Fatalf("unexpected pricing: in=%v out=%v", got.InUSDPerMTok, got.OutUSDPerMTok)
	}
	bad := dst["bad-price"]
	if bad.InUSDPerMTok != 0 || bad.OutUSDPerMTok != 0 {
		t.Fatalf("invalid pricing should be ignored: %+v", bad)
	}
}

func TestResolveCostPrecedence(t *testing.T) {
	rc := &config.RuntimeConfig{
		Prices: map[string]config.Price{
			"openai/override": {InUSDPerMTok: 5, OutUSDPerMTok: 15},
		},
	}
	c := &Client{cfg: config.NewHolder(rc)}
	c.modelCache = map[string]providerModelsEntry{
		"openai": {
			expires: time.Now().Add(time.Hour),
			models: []ProviderModel{
				{ID: "override", InUSDPerMTok: 1, OutUSDPerMTok: 2},
				{ID: "catalog", InUSDPerMTok: 2, OutUSDPerMTok: 8},
			},
		},
	}

	// Explicit JAMMY_MODEL_PRICES override beats cached catalog price.
	if got := c.resolveCost("openai", "override", 1_000_000, 1_000_000); got != 20 {
		t.Fatalf("override cost = %v, want 20", got)
	}
	// Cached catalog price used when no explicit override exists.
	if got := c.resolveCost("openai", "catalog", 1_000_000, 1_000_000); got != 10 {
		t.Fatalf("catalog cost = %v, want 10", got)
	}
	// Unknown model -> 0.
	if got := c.resolveCost("openai", "unknown", 1000, 1000); got != 0 {
		t.Fatalf("unknown cost = %v, want 0", got)
	}
}

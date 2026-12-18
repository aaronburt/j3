package llm

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestMergeProviderModels(t *testing.T) {
	name := "GPT-4o"
	owner := "openai"
	ctxLen := 128000
	resp := &schemas.BifrostListModelsResponse{
		Data: []schemas.Model{
			{ID: "gpt-4o", Name: &name, OwnedBy: &owner, ContextLength: &ctxLen, IsDeprecated: true},
			{ID: "gpt-4o"}, // duplicate ignored
			{ID: "  "},     // blank ignored
			{ID: "whisper-1"},
		},
	}
	dst := map[string]ProviderModel{}
	mergeProviderModels(dst, resp)
	if len(dst) != 2 {
		t.Fatalf("expected 2 models, got %+v", dst)
	}
	got := dst["gpt-4o"]
	if got.Name != "GPT-4o" || got.OwnedBy != "openai" || got.ContextLength != 128000 || !got.Deprecated {
		t.Fatalf("unexpected model entry: %+v", got)
	}
	if _, ok := dst["whisper-1"]; !ok {
		t.Fatalf("missing whisper-1: %+v", dst)
	}
}

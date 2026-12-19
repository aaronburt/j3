package llm

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestTokenCountFromResponse(t *testing.T) {
	if _, err := tokenCountFromResponse(nil); err == nil {
		t.Fatal("expected error for nil response")
	}
	if n, err := tokenCountFromResponse(&schemas.BifrostCountTokensResponse{InputTokens: 42}); err != nil || n != 42 {
		t.Fatalf("got %d %v, want 42 nil", n, err)
	}
	total := 99
	if n, err := tokenCountFromResponse(&schemas.BifrostCountTokensResponse{TotalTokens: &total}); err != nil || n != 99 {
		t.Fatalf("got %d %v, want 99 nil", n, err)
	}
	if _, err := tokenCountFromResponse(&schemas.BifrostCountTokensResponse{}); err == nil {
		t.Fatal("expected error for zero token response")
	}
}

package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

func TestRawContextLimit(t *testing.T) {
	nested := map[string]any{
		"data": []any{
			map[string]any{"id": "deepseek-v4.1-flash", "limit": map[string]any{"context": 1000000, "output": 65536}},
			map[string]any{"id": "other", "limit": map[string]any{"context": 200000}},
		},
	}
	flat := map[string]any{
		"data": []any{
			map[string]any{"id": "vendor/model-a", "context_length": 131072},
			map[string]any{"id": "model-b", "max_input_tokens": 32768},
		},
	}
	cases := []struct {
		name  string
		raw   any
		model string
		want  int
	}{
		{name: "nested map", raw: nested, model: "deepseek-v4.1-flash", want: 1000000},
		{name: "nested prefixed", raw: nested, model: "opencode-go/deepseek-v4.1-flash", want: 1000000},
		{name: "flat context length", raw: flat, model: "model-a", want: 131072},
		{name: "flat max input", raw: flat, model: "model-b", want: 32768},
		{name: "string", raw: `{"data":[{"id":"m","limit":{"context":64000}}]}`, model: "m", want: 64000},
		{name: "raw message", raw: json.RawMessage(`{"data":[{"id":"m","limit":{"context":32000}}]}`), model: "m", want: 32000},
		{name: "aggregated envelopes", raw: []any{map[string]any{"data": []any{map[string]any{"id": "m", "limit": map[string]any{"context": 48000}}}}}, model: "m", want: 48000},
		{name: "missing model", raw: nested, model: "missing", want: 0},
		{name: "nil", raw: nil, model: "m", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rawContextLimit(tc.raw, tc.model); got != tc.want {
				t.Fatalf("rawContextLimit = %d want %d", got, tc.want)
			}
		})
	}
}

func TestContextLimitFromResponse(t *testing.T) {
	limit := 262144
	resp := &schemas.BifrostListModelsResponse{
		Data: []schemas.Model{{ID: "openai/gpt-x", ContextLength: &limit}},
	}
	if got := contextLimitFromResponse(resp, "gpt-x"); got != 262144 {
		t.Fatalf("structured limit = %d", got)
	}
	resp = &schemas.BifrostListModelsResponse{
		Data:        []schemas.Model{{ID: "opencode-go/deepseek-v4.1-flash"}},
		ExtraFields: schemas.BifrostResponseExtraFields{RawResponse: `{"data":[{"id":"deepseek-v4.1-flash","limit":{"context":1000000}}]}`},
	}
	if got := contextLimitFromResponse(resp, "deepseek-v4.1-flash"); got != 1000000 {
		t.Fatalf("raw fallback limit = %d", got)
	}
}

func newLimitClient(t *testing.T, provider, body string, hits *atomic.Int32) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	rc := &config.RuntimeConfig{Providers: map[string]config.Provider{
		provider: {Name: provider, APIKey: "k", BaseURL: srv.URL},
	}}
	c, err := New(context.Background(), config.NewHolder(rc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestModelContextLimitFromProvider(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		body     string
		model    string
		want     int
	}{
		{
			name:     "opencode nested limit",
			provider: "opencode-go",
			body:     `{"object":"list","data":[{"id":"deepseek-v4.1-flash","limit":{"context":1000000,"output":65536}},{"id":"glm-5.1","limit":{"context":200000}}]}`,
			model:    "deepseek-v4.1-flash",
			want:     1000000,
		},
		{
			name:     "openai flat context length",
			provider: "openai",
			body:     `{"object":"list","data":[{"id":"gpt-x","context_length":131072}]}`,
			model:    "gpt-x",
			want:     131072,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			c := newLimitClient(t, tc.provider, tc.body, &hits)
			got, err := c.ModelContextLimit(context.Background(), tc.provider, tc.model)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("limit = %d want %d", got, tc.want)
			}
			if hits.Load() != 1 {
				t.Fatalf("hits = %d", hits.Load())
			}
			got, err = c.ModelContextLimit(context.Background(), tc.provider, tc.model)
			if err != nil || got != tc.want {
				t.Fatalf("cached = %d %v", got, err)
			}
			if hits.Load() != 1 {
				t.Fatalf("cache miss hits = %d", hits.Load())
			}
		})
	}
}

func TestModelContextLimitCachesFailure(t *testing.T) {
	var hits atomic.Int32
	c := newLimitClient(t, "opencode-go", `{"object":"list","data":[{"id":"known","limit":{"context":128000}}]}`, &hits)
	if _, err := c.ModelContextLimit(context.Background(), "opencode-go", "unknown"); err == nil {
		t.Fatal("expected error")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d", hits.Load())
	}
	if _, err := c.ModelContextLimit(context.Background(), "opencode-go", "unknown"); err == nil {
		t.Fatal("expected cached error")
	}
	if hits.Load() != 1 {
		t.Fatalf("failure not cached, hits = %d", hits.Load())
	}
	if _, err := c.ModelContextLimit(context.Background(), "nope", "known"); err == nil {
		t.Fatal("expected unconfigured provider error")
	}
}

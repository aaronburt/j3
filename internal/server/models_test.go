package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type fakeModelListerLLM struct {
	fakeLLM
	models  []llm.ProviderModel
	err     error
	lastRef bool
	lastPrv string
}

func (f *fakeModelListerLLM) ListProviderModels(_ context.Context, provider string, refresh bool) ([]llm.ProviderModel, error) {
	f.lastPrv = provider
	f.lastRef = refresh
	return f.models, f.err
}

func TestListProviderModelsEndpoint(t *testing.T) {
	fl := &fakeModelListerLLM{
		models: []llm.ProviderModel{
			{ID: "gpt-4o", Name: "GPT-4o", ContextLength: 128000},
			{ID: "whisper-1"},
		},
	}
	ts, srv := newTestServerWith(t, fl, nil)
	rc := cloneRuntime(srv.Config.Load())
	rc.Providers = map[string]config.Provider{"openai": {Name: "openai", APIKey: "sk-test"}}
	srv.Config.Store(rc)

	// Unauthenticated -> 401
	resp, err := http.Get(ts.URL + "/api/providers/openai/models")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", resp.StatusCode)
	}

	client := loginClient(t, ts)

	// Unknown provider -> 404
	status, _ := doJSON(t, client, http.MethodGet, ts.URL+"/api/providers/unknown/models", "")
	if status != http.StatusNotFound {
		t.Fatalf("unknown provider status %d want 404", status)
	}

	// Happy path + refresh=1
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/providers/openai/models?refresh=1", "")
	if status != http.StatusOK {
		t.Fatalf("status %d body %s", status, body)
	}
	if fl.lastPrv != "openai" || !fl.lastRef {
		t.Fatalf("expected provider=openai refresh=true, got %q %v", fl.lastPrv, fl.lastRef)
	}
	var out providerModelsJSON
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Provider != "openai" || len(out.Models) != 2 || out.Models[0].ID != "gpt-4o" {
		t.Fatalf("unexpected response %+v", out)
	}

	// Upstream error -> 502
	fl.err = errors.New("provider error")
	status, _ = doJSON(t, client, http.MethodGet, ts.URL+"/api/providers/openai/models", "")
	if status != http.StatusBadGateway {
		t.Fatalf("upstream error status %d want 502", status)
	}
}

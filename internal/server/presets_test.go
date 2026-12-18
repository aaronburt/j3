package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestProviderPresets(t *testing.T) {
	ts, _ := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/provider-presets", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var presets []providerPreset
	if err := json.Unmarshal(body, &presets); err != nil {
		t.Fatal(err)
	}
	if len(presets) != len(schemas.StandardProviders) {
		t.Fatalf("got %d presets want %d", len(presets), len(schemas.StandardProviders))
	}
	byID := make(map[string]providerPreset, len(presets))
	for _, p := range presets {
		if p.Label == "" {
			t.Fatalf("preset %q missing label", p.ID)
		}
		byID[p.ID] = p
	}
	if p := byID["opencode-go"]; p.Label != "OpenCode Go" || p.BaseURL != "https://opencode.ai/zen/go" {
		t.Fatalf("opencode-go preset %+v", p)
	}
	if p := byID["opencode-zen"]; p.Label != "OpenCode Zen" || p.BaseURL != "https://opencode.ai/zen" {
		t.Fatalf("opencode-zen preset %+v", p)
	}
	if p := byID["openai"]; p.BaseURL != "https://api.openai.com" {
		t.Fatalf("openai preset %+v", p)
	}
}

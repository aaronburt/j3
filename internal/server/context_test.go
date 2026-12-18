package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aaronburt/j3/internal/config"
)

type limitFakeLLM struct {
	fakeLLM
	limit int
}

func (l *limitFakeLLM) ModelContextLimit(context.Context, string, string) (int, error) {
	return l.limit, nil
}

func TestContextInfoEndpointUsesProviderLimit(t *testing.T) {
	ts, srv := newSettingsServer(t, settingsFixture())
	srv.Agent.LLM = &limitFakeLLM{limit: 1000000}
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/context?provider=openai&model=gpt-4o", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var got contextInfoJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ContextLimit != 1000000 || got.CompactLimit != 750000 {
		t.Fatalf("info %+v", got)
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"compact_limit":400000}`)
	if status != http.StatusOK {
		t.Fatalf("settings status %d %s", status, body)
	}
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/context?provider=openai&model=gpt-4o", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ContextLimit != 1000000 || got.CompactLimit != 400000 {
		t.Fatalf("configured info %+v", got)
	}
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/context?provider=nope&model=gpt-4o", "")
	if status != http.StatusBadRequest {
		t.Fatalf("unknown provider status %d %s", status, body)
	}
}

func TestCompactLimitSettingValidation(t *testing.T) {
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"compact_limit":2048}`)
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var updated settingsJSON
	if err := json.Unmarshal(body, &updated); err != nil || updated.CompactLimit != 2048 {
		t.Fatalf("updated %+v %v", updated, err)
	}
	persisted, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil || persisted.CompactLimit != 2048 {
		t.Fatalf("persisted %+v %v", persisted, err)
	}
	for _, value := range []string{"512", "-1", "10000001"} {
		status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"compact_limit":`+value+`}`)
		if status != http.StatusBadRequest {
			t.Fatalf("value %s status %d %s", value, status, body)
		}
	}
	if srv.Config.Load().CompactLimit != 2048 {
		t.Fatalf("invalid update changed config: %+v", srv.Config.Load())
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"compact_limit":0}`)
	if status != http.StatusOK {
		t.Fatalf("reset status %d %s", status, body)
	}
	if err := json.Unmarshal(body, &updated); err != nil || updated.CompactLimit != 0 {
		t.Fatalf("reset %+v %v", updated, err)
	}
}

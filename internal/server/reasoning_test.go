package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aaronburt/j3/internal/config"
)

func TestReasoningEffortSetting(t *testing.T) {
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"reasoning_effort":"high"}`)
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var updated settingsJSON
	if err := json.Unmarshal(body, &updated); err != nil || updated.ReasoningEffort != "high" {
		t.Fatalf("updated %+v %v", updated, err)
	}
	persisted, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil || persisted.ReasoningEffort != "high" {
		t.Fatalf("persisted %+v %v", persisted, err)
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"reasoning_effort":"extreme"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid status %d %s", status, body)
	}
	if srv.Config.Load().ReasoningEffort != "high" {
		t.Fatalf("invalid update changed config: %+v", srv.Config.Load())
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"reasoning_effort":""}`)
	if status != http.StatusOK {
		t.Fatalf("reset status %d %s", status, body)
	}
	if err := json.Unmarshal(body, &updated); err != nil || updated.ReasoningEffort != "auto" {
		t.Fatalf("reset %+v %v", updated, err)
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"reasoning_effort":"auto"}`)
	if status != http.StatusOK {
		t.Fatalf("auto status %d %s", status, body)
	}
	if err := json.Unmarshal(body, &updated); err != nil || updated.ReasoningEffort != "auto" {
		t.Fatalf("auto %+v %v", updated, err)
	}
}

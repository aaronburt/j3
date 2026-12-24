package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

var testCipherKey = bytes.Repeat([]byte{9}, 32)

func newSettingsServer(t *testing.T, rc *config.RuntimeConfig) (*httptest.Server, *Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cipher, err := config.NewCipher(testCipherKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewHolder(rc)
	srv := &Server{
		Store:       st,
		Config:      cfg,
		Cipher:      cipher,
		Agent:       &agent.Agent{Store: st, LLM: &fakeLLM{}, Workspace: noWorkspace{}, Config: cfg},
		AccessToken: testAccessToken,
		SessionKey:  testSessionKey,
		WorkspaceHealth: func(context.Context) (ipc.HealthResponse, error) {
			return ipc.HealthResponse{Status: "ok"}, nil
		},
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func sendSettingsJSON(client *http.Client, method, url, body string) (int, []byte, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, out, nil
}

func doJSON(t *testing.T, client *http.Client, method, url, body string) (int, []byte) {
	t.Helper()
	status, out, err := sendSettingsJSON(client, method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	return status, out
}

func settingsFixture() *config.RuntimeConfig {
	return &config.RuntimeConfig{
		Providers: map[string]config.Provider{
			"openai": {
				Name:    "openai",
				APIKey:  "sk-live-secret-1234563f9a",
				BaseURL: "https://api.openai.com/v1",
				Models:  []string{"gpt-4o", "gpt-4o-mini"},
			},
			"anthropic": {
				Name:    "anthropic",
				APIKey:  "sk-ant-secret-2222",
				BaseURL: "https://api.anthropic.com",
				Models:  []string{"claude"},
			},
		},
		DefaultProvider: "openai",
		DefaultModel:    "gpt-4o",
		Fallbacks:       []string{"anthropic/claude"},
		Approvals:       map[string]string{"shell_exec": "ask"},
	}
}

func TestKeyHint(t *testing.T) {
	cases := []struct{ key, want string }{
		{"", ""},
		{"a", "••••"},
		{"abcd", "••••"},
		{"abcde", "••••"},
		{"123456789012", "••••"},
		{"1234567890123", "••••0123"},
		{"sk-live-secret-1234563f9a", "••••3f9a"},
		{"ключ-1234-секрет-5678", "••••5678"},
	}
	for _, tc := range cases {
		if got := keyHint(tc.key); got != tc.want {
			t.Errorf("keyHint(%q) = %q want %q", tc.key, got, tc.want)
		}
	}
}

func TestGetSettingsHidesAPIKey(t *testing.T) {
	rc := &config.RuntimeConfig{
		Providers: map[string]config.Provider{
			"openai": {
				Name:    "openai",
				APIKey:  "sk-live-secret-1234563f9a",
				BaseURL: "https://api.openai.com/v1",
				Models:  []string{"gpt-4o", "gpt-4o-mini"},
			},
			"ollama": {
				Name:    "ollama",
				BaseURL: "http://localhost:11434/v1",
				Models:  []string{"llama3"},
			},
		},
		DefaultProvider: "openai",
		DefaultModel:    "gpt-4o",
		Fallbacks:       []string{"ollama/llama3"},
		Approvals:       map[string]string{"shell_exec": "ask", "file_write": "deny"},
	}
	ts, _ := newSettingsServer(t, rc)
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/settings", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	if strings.Contains(string(body), "sk-live-secret-1234563f9a") {
		t.Fatalf("response leaked api key: %s", body)
	}
	var got settingsJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultProvider != "openai" || got.DefaultModel != "gpt-4o" ||
		!reflect.DeepEqual(got.Fallbacks, []string{"ollama/llama3"}) || !reflect.DeepEqual(got.Approvals, map[string]string{"shell_exec": "ask", "file_write": "deny"}) {
		t.Fatalf("settings %+v", got)
	}
	if len(got.Providers) != 2 || got.Providers[0].Name != "ollama" || got.Providers[1].Name != "openai" {
		t.Fatalf("providers %+v", got.Providers)
	}
	ollama := got.Providers[0]
	if ollama.Configured || ollama.KeyHint != "" || ollama.BaseURL != "http://localhost:11434/v1" || !reflect.DeepEqual(ollama.Models, []string{"llama3"}) {
		t.Fatalf("ollama %+v", ollama)
	}
	openai := got.Providers[1]
	if !openai.Configured || openai.KeyHint != "••••3f9a" || openai.BaseURL != "https://api.openai.com/v1" || len(openai.Models) != 2 {
		t.Fatalf("openai %+v", openai)
	}
}

func TestPutSettingsValidation(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		body   string
		status int
		check  func(t *testing.T, got *config.RuntimeConfig)
	}{
		{
			name:   "malformed",
			body:   `{`,
			status: http.StatusBadRequest,
		},
		{
			name:   "unknown default provider",
			body:   `{"default_provider":"nope"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "empty default provider",
			body:   `{"default_provider":""}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "fallback missing model",
			body:   `{"fallbacks":["openai/"]}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "fallback missing slash",
			body:   `{"fallbacks":["openai"]}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "fallback missing provider",
			body:   `{"fallbacks":["/m"]}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "fallback unknown provider",
			body:   `{"fallbacks":["nope/m"]}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "approval bad mode",
			body:   `{"approvals":{"shell_exec":"maybe"}}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "approval empty tool",
			body:   `{"approvals":{"":"auto"}}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "approval tool too long",
			body:   `{"approvals":{"` + strings.Repeat("a", 65) + `":"auto"}}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "valid default provider",
			body:   `{"default_provider":"anthropic"}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if got.DefaultProvider != "anthropic" {
					t.Fatalf("default provider %q", got.DefaultProvider)
				}
			},
		},
		{
			name:   "valid default model",
			body:   `{"default_model":"gpt-4o-mini"}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if got.DefaultModel != "gpt-4o-mini" {
					t.Fatalf("default model %q", got.DefaultModel)
				}
			},
		},
		{
			name:   "default model strips provider prefix",
			body:   `{"default_model":"openai/openai/gpt-4o-mini"}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if got.DefaultModel != "gpt-4o-mini" {
					t.Fatalf("default model %q", got.DefaultModel)
				}
			},
		},
		{
			name:   "valid fallbacks",
			body:   `{"fallbacks":["openai/gpt-4o","anthropic/claude"]}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if !reflect.DeepEqual(got.Fallbacks, []string{"openai/gpt-4o", "anthropic/claude"}) {
					t.Fatalf("fallbacks %v", got.Fallbacks)
				}
			},
		},
		{
			name:   "clear fallbacks",
			body:   `{"fallbacks":[]}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if len(got.Fallbacks) != 0 {
					t.Fatalf("fallbacks %v", got.Fallbacks)
				}
			},
		},
		{
			name:   "valid approvals",
			body:   `{"approvals":{"shell_exec":"smart","file_write":"deny","web_fetch":"auto"}}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				want := map[string]string{"shell_exec": "smart", "file_write": "deny", "web_fetch": "auto"}
				if !reflect.DeepEqual(got.Approvals, want) {
					t.Fatalf("approvals %v", got.Approvals)
				}
			},
		},
		{
			name:   "clear approvals",
			body:   `{"approvals":{}}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if len(got.Approvals) != 0 {
					t.Fatalf("approvals %v", got.Approvals)
				}
			},
		},
		{
			name:   "partial update keeps other fields",
			body:   `{"default_model":"gpt-4o-mini","goal_steps":5}`,
			status: http.StatusOK,
			check: func(t *testing.T, got *config.RuntimeConfig) {
				if got.DefaultModel != "gpt-4o-mini" || got.GoalSteps != 5 || got.DefaultProvider != "openai" ||
					!reflect.DeepEqual(got.Fallbacks, []string{"anthropic/claude"}) || got.Providers["openai"].APIKey != "sk-live-secret-1234563f9a" {
					t.Fatalf("config %+v", got)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts, srv := newSettingsServer(t, settingsFixture())
			client := loginClient(t, ts)
			before := srv.Config.Load()
			status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", tc.body)
			if status != tc.status {
				t.Fatalf("status %d want %d body %s", status, tc.status, body)
			}
			if tc.status != http.StatusOK {
				if srv.Config.Load() != before {
					t.Fatal("failed update swapped config")
				}
				if _, err := config.Load(ctx, srv.Store, srv.Cipher); !errors.Is(err, config.ErrNoRuntime) || !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("failed update persisted: %v", err)
				}
				var e map[string]string
				if err := json.Unmarshal(body, &e); err != nil || e["error"] == "" {
					t.Fatalf("error body %s", body)
				}
				return
			}
			var resp settingsJSON
			if err := json.Unmarshal(body, &resp); err != nil {
				t.Fatal(err)
			}
			persisted, err := config.Load(ctx, srv.Store, srv.Cipher)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(settingsFrom(srv.Config.Load()), settingsFrom(persisted)) {
				t.Fatalf("holder %+v persisted %+v", srv.Config.Load(), persisted)
			}
			if !reflect.DeepEqual(settingsFrom(persisted), resp) {
				t.Fatalf("response %+v differs from persisted %+v", resp, settingsFrom(persisted))
			}
			if tc.check != nil {
				tc.check(t, persisted)
			}
		})
	}
}

func TestSettingsCopyOnWrite(t *testing.T) {
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	prev := srv.Config.Load()
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"default_model":"gpt-4o-mini","approvals":{"shell_exec":"deny"}}`)
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	next := srv.Config.Load()
	if next == prev {
		t.Fatal("holder pointer was not swapped")
	}
	if prev.DefaultModel != "gpt-4o" || prev.Approvals["shell_exec"] != "ask" {
		t.Fatalf("previous config mutated %+v", prev)
	}
	if next.DefaultModel != "gpt-4o-mini" || next.Approvals["shell_exec"] != "deny" {
		t.Fatalf("next config %+v", next)
	}
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/openai", `{"models":["gpt-4o-mini"]}`)
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	if !reflect.DeepEqual(prev.Providers["openai"].Models, []string{"gpt-4o", "gpt-4o-mini"}) {
		t.Fatalf("previous provider models mutated %v", prev.Providers["openai"].Models)
	}
}

func TestProviderNameValidation(t *testing.T) {
	valid := []string{"openai", "opencode-go", "a.b_c-1", strings.Repeat("a", 64), "ключ"}
	for _, name := range valid {
		if !validProviderName(name) {
			t.Errorf("%q should be valid", name)
		}
	}
	invalid := []string{"", " ", "a b", "a\tb", "a\nb", "a/b", "a\u00a0b", strings.Repeat("a", 65)}
	for _, name := range invalid {
		if validProviderName(name) {
			t.Errorf("%q should be invalid", name)
		}
	}

	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	before := srv.Config.Load()
	for _, name := range []string{"a b", "a\tb", strings.Repeat("a", 65)} {
		encoded := url.PathEscape(name)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			status, body := doJSON(t, client, method, ts.URL+"/api/providers/"+encoded, `{"api_key":"sk-should-not-save-1234"}`)
			if status != http.StatusBadRequest {
				t.Fatalf("%s %q: status %d %s", method, name, status, body)
			}
		}
	}
	if srv.Config.Load() != before {
		t.Fatal("invalid provider name mutated config")
	}
}

func TestProviderEndpoints(t *testing.T) {
	ctx := context.Background()
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)

	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/ollama", `{"api_key":"sk-local-secret-3333","base_url":"http://127.0.0.1:11434/v1","models":["llama3","qwen"]}`)
	if status != http.StatusOK {
		t.Fatalf("create status %d %s", status, body)
	}
	if strings.Contains(string(body), "sk-local-secret-3333") {
		t.Fatalf("response leaked key: %s", body)
	}
	var resp settingsJSON
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	local := srv.Config.Load().Providers["ollama"]
	if local.Name != "ollama" || local.APIKey != "sk-local-secret-3333" || local.BaseURL != "http://127.0.0.1:11434/v1" || !reflect.DeepEqual(local.Models, []string{"llama3", "qwen"}) {
		t.Fatalf("created provider %+v", local)
	}
	var localJSON *providerJSON
	for i := range resp.Providers {
		if resp.Providers[i].Name == "ollama" {
			localJSON = &resp.Providers[i]
		}
	}
	if localJSON == nil || !localJSON.Configured || localJSON.KeyHint != "••••3333" {
		t.Fatalf("provider json %+v", resp.Providers)
	}

	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/ollama", `{"base_url":"https://example.com/v1"}`)
	if status != http.StatusOK {
		t.Fatalf("update status %d %s", status, body)
	}
	local = srv.Config.Load().Providers["ollama"]
	if local.APIKey != "sk-local-secret-3333" || local.BaseURL != "https://example.com/v1" || !reflect.DeepEqual(local.Models, []string{"llama3", "qwen"}) {
		t.Fatalf("updated provider %+v", local)
	}

	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/ollama", `{"api_key":"sk-local-rotated-9999"}`)
	if status != http.StatusOK || strings.Contains(string(body), "sk-local-rotated-9999") {
		t.Fatalf("rotate status %d %s", status, body)
	}
	local = srv.Config.Load().Providers["ollama"]
	if local.APIKey != "sk-local-rotated-9999" || local.BaseURL != "https://example.com/v1" {
		t.Fatalf("rotated provider %+v", local)
	}

	for _, bad := range []string{`{"base_url":"ftp://example.com"}`, `{"base_url":"not a url"}`, `{"base_url":"https://"}`, `{`} {
		status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/ollama", bad)
		if status != http.StatusBadRequest {
			t.Fatalf("bad body %s: status %d %s", bad, status, body)
		}
	}
	local = srv.Config.Load().Providers["ollama"]
	if local.BaseURL != "https://example.com/v1" || local.APIKey != "sk-local-rotated-9999" {
		t.Fatalf("invalid update mutated provider %+v", local)
	}

	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"default_provider":"ollama","fallbacks":["ollama/llama3","openai/gpt-4o"]}`)
	if status != http.StatusOK {
		t.Fatalf("default status %d %s", status, body)
	}
	status, body = doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/ollama", "")
	if status != http.StatusOK {
		t.Fatalf("delete status %d %s", status, body)
	}
	after := srv.Config.Load()
	if _, ok := after.Providers["ollama"]; ok || after.DefaultProvider != "" || !reflect.DeepEqual(after.Fallbacks, []string{"openai/gpt-4o"}) {
		t.Fatalf("after delete %+v", after)
	}
	if _, ok := after.Providers["openai"]; !ok {
		t.Fatal("unrelated provider removed")
	}
	persisted, err := config.Load(ctx, srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(settingsFrom(persisted), settingsFrom(after)) {
		t.Fatalf("persisted %+v holder %+v", persisted, after)
	}
	status, _ = doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/ollama", "")
	if status != http.StatusNotFound {
		t.Fatalf("second delete status %d", status)
	}
	status, _ = doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/missing", "")
	if status != http.StatusNotFound {
		t.Fatalf("missing delete status %d", status)
	}
}

func TestSettingsMutationsSerialized(t *testing.T) {
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("p%d", i)
			status, body, err := sendSettingsJSON(client, http.MethodPut, ts.URL+"/api/providers/"+name, `{"api_key":"sk-parallel-key-0000000000","models":["m"]}`)
			if err != nil {
				errs <- fmt.Sprintf("%s: %v", name, err)
				return
			}
			if status != http.StatusOK {
				errs <- fmt.Sprintf("%s: status %d %s", name, status, body)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	current := srv.Config.Load()
	if len(current.Providers) != 2+workers {
		t.Fatalf("providers %d", len(current.Providers))
	}
	for i := range workers {
		name := fmt.Sprintf("p%d", i)
		if _, ok := current.Providers[name]; !ok {
			t.Fatalf("lost provider %s", name)
		}
	}
	persisted, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(settingsFrom(persisted), settingsFrom(current)) {
		t.Fatalf("persisted %+v holder %+v", persisted, current)
	}
}

func TestSettingsSyncHookAndRollback(t *testing.T) {
	ctx := context.Background()
	ts, srv := newSettingsServer(t, settingsFixture())
	client := loginClient(t, ts)
	var calls []*config.RuntimeConfig
	failNext := false
	srv.SyncProviders = func(rc *config.RuntimeConfig) error {
		calls = append(calls, rc)
		if failNext {
			failNext = false
			return errors.New("sync failed")
		}
		return nil
	}
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/providers/gemini", `{"api_key":"sk-gemini-1234567890"}`)
	if status != http.StatusOK {
		t.Fatalf("create status %d %s", status, body)
	}
	if len(calls) != 1 || calls[0] != srv.Config.Load() {
		t.Fatalf("sync calls %d", len(calls))
	}
	if _, ok := calls[0].Providers["gemini"]; !ok {
		t.Fatalf("sync config missing provider %+v", calls[0])
	}
	status, body = doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/gemini", "")
	if status != http.StatusOK || len(calls) != 2 {
		t.Fatalf("delete status %d calls %d body %s", status, len(calls), body)
	}
	if _, ok := calls[1].Providers["gemini"]; ok {
		t.Fatal("sync config still has deleted provider")
	}

	old := srv.Config.Load()
	failNext = true
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"goal_steps":20}`)
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "sync failed") {
		t.Fatalf("failed sync status %d %s", status, body)
	}
	if srv.Config.Load() != old {
		t.Fatal("holder not restored after sync failure")
	}
	if len(calls) != 4 || calls[2].GoalSteps != 20 || calls[3] != old {
		t.Fatalf("rollback calls %d", len(calls))
	}
	persisted, err := config.Load(ctx, srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(settingsFrom(persisted), settingsFrom(old)) {
		t.Fatalf("persisted %+v old %+v", persisted, old)
	}
}

func TestStatusEndpoint(t *testing.T) {
	ts, srv := newSettingsServer(t, &config.RuntimeConfig{Providers: map[string]config.Provider{}})
	client := loginClient(t, ts)
	srv.WorkspaceHealth = func(context.Context) (ipc.HealthResponse, error) {
		return ipc.HealthResponse{Status: "ok", UptimeSec: 42, DiskFreeBytes: 1000}, nil
	}
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/status", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var okResp struct {
		Core           string              `json:"core"`
		Workspace      *ipc.HealthResponse `json:"workspace"`
		WorkspaceError *string             `json:"workspace_error"`
	}
	if err := json.Unmarshal(body, &okResp); err != nil {
		t.Fatal(err)
	}
	if okResp.Core != "ok" || okResp.Workspace == nil || okResp.Workspace.UptimeSec != 42 || okResp.WorkspaceError != nil {
		t.Fatalf("ok response %+v", okResp)
	}
	srv.WorkspaceHealth = func(context.Context) (ipc.HealthResponse, error) {
		return ipc.HealthResponse{}, errors.New("sandbox down")
	}
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/status", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var errResp struct {
		Core           string              `json:"core"`
		Workspace      *ipc.HealthResponse `json:"workspace"`
		WorkspaceError *string             `json:"workspace_error"`
	}
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Core != "ok" || errResp.Workspace != nil || errResp.WorkspaceError == nil || *errResp.WorkspaceError != "sandbox down" {
		t.Fatalf("error response %+v", errResp)
	}
}

type statusWebResponse struct {
	Search  string `json:"search"`
	Browser string `json:"browser"`
}

func TestStatusWebProbes(t *testing.T) {
	searchOK := true
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		if !searchOK {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(search.Close)
	cdp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"Browser":"test"}`))
	}))
	t.Cleanup(cdp.Close)

	ts, srv := newSettingsServer(t, &config.RuntimeConfig{Providers: map[string]config.Provider{}})
	client := loginClient(t, ts)

	read := func() statusWebResponse {
		t.Helper()
		status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/status", "")
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, body)
		}
		var resp statusWebResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	if got := read(); got.Search != "not configured" || got.Browser != "not configured" {
		t.Fatalf("missing config: %+v", got)
	}

	srv.SearxngURL = search.URL + "/"
	srv.BrowserCDP = "ws://" + strings.TrimPrefix(cdp.URL, "http://")
	if got := read(); got.Search != "ok" || got.Browser != "ok" {
		t.Fatalf("healthy: %+v", got)
	}

	tlsCDP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"Browser":"test"}`))
	}))
	t.Cleanup(tlsCDP.Close)
	origClient := probeClient
	probeClient = tlsCDP.Client()
	probeClient.Timeout = probeTimeout
	probeClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	t.Cleanup(func() { probeClient = origClient })
	srv.BrowserCDP = "wss://" + strings.TrimPrefix(tlsCDP.URL, "https://")
	if got := read(); got.Search != "ok" || got.Browser != "ok" {
		t.Fatalf("secure cdp: %+v", got)
	}
	probeClient = origClient
	srv.BrowserCDP = "ws://" + strings.TrimPrefix(cdp.URL, "http://")

	searchOK = false
	if got := read(); got.Search != "status 503" || got.Browser != "ok" {
		t.Fatalf("search down: %+v", got)
	}

	srv.BrowserCDP = "ws://"
	if got := read(); got.Search != "status 503" || got.Browser != "invalid browser cdp url" {
		t.Fatalf("bad cdp: %+v", got)
	}
	srv.BrowserCDP = "ftp://jammy-browser:9222"
	if got := read(); got.Browser != "invalid browser cdp url" {
		t.Fatalf("bad cdp scheme: %+v", got)
	}
}

func TestSettingsPreservesPricesAndMCP(t *testing.T) {
	rc := settingsFixture()
	rc.Prices = map[string]config.Price{"openai/gpt-4o": {InUSDPerMTok: 1.25, OutUSDPerMTok: 2.5}}
	rc.MCPServers = []config.MCPServer{{
		Name: "alpha", URL: "https://mcp.example/mcp",
		Headers: map[string]string{"Authorization": "Bearer secret"},
	}}
	ts, srv := newSettingsServer(t, rc)
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"goal_steps":12}`)
	if status != http.StatusOK {
		t.Fatalf("status %d body %s", status, body)
	}
	check := func(label string, got *config.RuntimeConfig) {
		t.Helper()
		if got.Prices["openai/gpt-4o"] != (config.Price{InUSDPerMTok: 1.25, OutUSDPerMTok: 2.5}) {
			t.Fatalf("%s prices %+v", label, got.Prices)
		}
		if len(got.MCPServers) != 1 || got.MCPServers[0].Name != "alpha" || got.MCPServers[0].Headers["Authorization"] != "Bearer secret" {
			t.Fatalf("%s mcp %+v", label, got.MCPServers)
		}
	}
	check("memory", srv.Config.Load())
	loaded, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	check("stored", loaded)
}

func TestMediaSettings(t *testing.T) {
	rc := settingsFixture()
	ts, srv := newSettingsServer(t, rc)
	client := loginClient(t, ts)

	// Invalid format -> 400
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"media":{"vision":"gpt-4o"}}`); status != http.StatusBadRequest {
		t.Fatalf("bad format status %d want 400", status)
	}
	// Unknown provider -> 400
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"media":{"audio_in":"missing/whisper-1"}}`); status != http.StatusBadRequest {
		t.Fatalf("unknown provider status %d want 400", status)
	}
	// Invalid mode -> 400
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"media":{"audio_in_mode":"magic"}}`); status != http.StatusBadRequest {
		t.Fatalf("bad mode status %d want 400", status)
	}

	// Valid media settings persist
	payload := `{"media":{"vision":"openai/gpt-4o","ocr":"openai/ocr-1","audio_in":"anthropic/claude","audio_in_mode":"chat_audio","audio_out":"openai/tts-1","audio_out_voice":"alloy"}}`
	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", payload)
	if status != http.StatusOK {
		t.Fatalf("save media status %d body %s", status, body)
	}
	var got settingsJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	want := config.MediaConfig{
		Vision:        "openai/gpt-4o",
		OCR:           "openai/ocr-1",
		AudioIn:       "anthropic/claude",
		AudioInMode:   "chat_audio",
		AudioOut:      "openai/tts-1",
		AudioOutVoice: "alloy",
	}
	if got.Media != want {
		t.Fatalf("got media %+v want %+v", got.Media, want)
	}
	loaded, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Media != want {
		t.Fatalf("loaded media %+v want %+v", loaded.Media, want)
	}

	// Duplicate provider prefixes normalize to canonical provider/model
	payload = `{"media":{"vision":"openai/openai/gpt-4o","ocr":"openai/ocr-1","audio_in":"anthropic/claude","audio_in_mode":"chat_audio","audio_out":"openai/tts-1","audio_out_voice":"alloy"}}`
	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", payload)
	if status != http.StatusOK {
		t.Fatalf("save prefixed media status %d body %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Media.Vision != "openai/gpt-4o" {
		t.Fatalf("normalized vision %q", got.Media.Vision)
	}

	// Deleting openai clears Vision, OCR, and AudioOut but keeps AudioIn (anthropic)
	status, body = doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/openai", "")
	if status != http.StatusOK {
		t.Fatalf("delete provider status %d body %s", status, body)
	}
	var after settingsJSON
	if err := json.Unmarshal(body, &after); err != nil {
		t.Fatal(err)
	}
	if after.Media.Vision != "" || after.Media.OCR != "" || after.Media.AudioOut != "" || after.Media.AudioIn != "anthropic/claude" {
		t.Fatalf("unexpected media after delete openai: %+v", after.Media)
	}
}

type listingLLM struct {
	*fakeLLM
	models []llm.ProviderModel
}

func (l listingLLM) ListProviderModels(context.Context, string, bool) ([]llm.ProviderModel, error) {
	return l.models, nil
}

func TestCheckMediaImageSupport(t *testing.T) {
	s := &Server{Agent: &agent.Agent{LLM: listingLLM{fakeLLM: &fakeLLM{}, models: []llm.ProviderModel{
		{ID: "glm-5.3", InputModalities: []string{"text"}},
		{ID: "glm-5.4", InputModalities: []string{"text", "image", "pdf"}},
		{ID: "nometa"},
	}}}}
	old := &config.RuntimeConfig{}
	mk := func(vision, ocr string) *config.RuntimeConfig {
		return &config.RuntimeConfig{Media: config.MediaConfig{Vision: vision, OCR: ocr}}
	}
	ctx := context.Background()
	if err := s.checkMediaImageSupport(ctx, old, mk("opencode-go/glm-5.3", "")); err == nil || !strings.Contains(err.Error(), "does not accept image input") {
		t.Fatalf("text-only vision accepted: %v", err)
	}
	if err := s.checkMediaImageSupport(ctx, old, mk("", "opencode-go/glm-5.3")); err == nil {
		t.Fatal("text-only ocr accepted")
	}
	for _, ref := range []string{"opencode-go/glm-5.4", "opencode-go/nometa", "opencode-go/unlisted"} {
		if err := s.checkMediaImageSupport(ctx, old, mk(ref, ref)); err != nil {
			t.Fatalf("%s rejected: %v", ref, err)
		}
	}
	// Unchanged values are not re-validated.
	if err := s.checkMediaImageSupport(ctx, mk("opencode-go/glm-5.3", ""), mk("opencode-go/glm-5.3", "")); err != nil {
		t.Fatalf("unchanged rejected: %v", err)
	}
}

func TestClassifierModelSetting(t *testing.T) {
	rc := settingsFixture()
	ts, srv := newSettingsServer(t, rc)
	client := loginClient(t, ts)

	// Unset by default: the payload carries an empty value.
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/settings", "")
	if status != http.StatusOK {
		t.Fatalf("get status %d body %s", status, body)
	}
	var got settingsJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ClassifierModel != "" {
		t.Fatalf("default classifier_model %q want empty", got.ClassifierModel)
	}

	if got.ClassifierReasoning != "auto" {
		t.Fatalf("default classifier_reasoning %q want auto", got.ClassifierReasoning)
	}
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_reasoning":"extreme"}`); status != http.StatusBadRequest {
		t.Fatalf("bad classifier_reasoning status %d want 400", status)
	}
	if status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_reasoning":"off"}`); status != http.StatusOK {
		t.Fatalf("set classifier_reasoning status %d body %s", status, body)
	}
	if got := srv.Config.Load().ClassifierReasoning; got != "off" {
		t.Fatalf("classifier_reasoning %q want off", got)
	}

	if got.GoalReasoning != config.GoalReasoningHighest {
		t.Fatalf("default goal_reasoning %q", got.GoalReasoning)
	}
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"goal_reasoning":"extreme"}`); status != http.StatusBadRequest {
		t.Fatalf("bad goal_reasoning status %d want 400", status)
	}
	// A later change to something else keeps it.
	for _, body := range []string{`{"goal_reasoning":"low"}`, `{"goal_steps":50}`} {
		if status, out := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", body); status != http.StatusOK {
			t.Fatalf("%s: status %d body %s", body, status, out)
		}
	}
	if got := srv.Config.Load().GoalReasoning; got != "low" {
		t.Fatalf("goal_reasoning %q want low", got)
	}

	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_model":"small"}`); status != http.StatusBadRequest {
		t.Fatalf("bad format status %d want 400", status)
	}
	if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_model":"missing/small"}`); status != http.StatusBadRequest {
		t.Fatalf("unknown provider status %d want 400", status)
	}

	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_model":"openai/openai/gpt-4o-mini"}`)
	if status != http.StatusOK {
		t.Fatalf("save status %d body %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ClassifierModel != "openai/gpt-4o-mini" {
		t.Fatalf("classifier_model %q", got.ClassifierModel)
	}
	loaded, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ClassifierModel != "openai/gpt-4o-mini" {
		t.Fatalf("stored classifier_model %q", loaded.ClassifierModel)
	}

	// Other updates leave it alone; an empty string clears it.
	if status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"goal_steps":10}`); status != http.StatusOK {
		t.Fatalf("status %d body %s", status, body)
	}
	if srv.Config.Load().ClassifierModel != "openai/gpt-4o-mini" {
		t.Fatalf("classifier_model lost: %q", srv.Config.Load().ClassifierModel)
	}
	if status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_model":""}`); status != http.StatusOK {
		t.Fatalf("clear status %d body %s", status, body)
	}
	if srv.Config.Load().ClassifierModel != "" {
		t.Fatalf("classifier_model not cleared: %q", srv.Config.Load().ClassifierModel)
	}

	// Deleting the provider clears a classifier model that uses it.
	doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"classifier_model":"openai/gpt-4o-mini"}`)
	if status, body := doJSON(t, client, http.MethodDelete, ts.URL+"/api/providers/openai", ""); status != http.StatusOK {
		t.Fatalf("delete status %d body %s", status, body)
	}
	if srv.Config.Load().ClassifierModel != "" {
		t.Fatalf("classifier_model survived provider delete: %q", srv.Config.Load().ClassifierModel)
	}
}

func TestHeartbeatSettingAndFile(t *testing.T) {
	ts, srv := newSettingsServer(t, &config.RuntimeConfig{Providers: map[string]config.Provider{}})
	srv.Brain = &agent.Brain{Dir: t.TempDir()}
	client := loginClient(t, ts)
	if _, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/settings", ""); !strings.Contains(string(body), `"heartbeat_minutes":15`) {
		t.Fatalf("default: %s", body)
	}
	for _, bad := range []string{"-1", "1441"} {
		if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"heartbeat_minutes":`+bad+`}`); status != http.StatusBadRequest {
			t.Fatalf("%s: status %d", bad, status)
		}
	}
	// 0 is off, which a later save of another setting must not undo.
	for _, body := range []string{`{"heartbeat_minutes":0}`, `{"goal_steps":20}`} {
		if status, out := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", body); status != http.StatusOK {
			t.Fatalf("%s: %d %s", body, status, out)
		}
	}
	if got := srv.Config.Load().Heartbeat(); got != 0 {
		t.Fatalf("heartbeat %d", got)
	}
	if status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/heartbeat", `{"content":"Be brief."}`); status != http.StatusNoContent && status != http.StatusOK {
		t.Fatalf("save file: %d %s", status, body)
	}
	if _, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/heartbeat", ""); !strings.Contains(string(body), "Be brief.") {
		t.Fatalf("file: %s", body)
	}
}

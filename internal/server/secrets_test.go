package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/config"
)

func TestSecretsAPIIsWriteOnly(t *testing.T) {
	s := &Server{Config: config.NewHolder(&config.RuntimeConfig{})}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/secrets", s.listSecrets)
	mux.HandleFunc("PUT /api/secrets/{name}", s.putSecret)
	mux.HandleFunc("DELETE /api/secrets/{name}", s.deleteSecret)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	const val = "sk-live-0123456789abcdef"
	if w := do("PUT", "/api/secrets/GEMINI_KEY", `{"value":"`+val+`","hosts":["Generativelanguage.googleapis.com"]}`); w.Code != 200 || strings.Contains(w.Body.String(), val) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/secrets", ""); strings.Contains(w.Body.String(), val) || !strings.Contains(w.Body.String(), "generativelanguage.googleapis.com") {
		t.Fatalf("list: %s", w.Body)
	}
	// hosts-only update keeps the value
	do("PUT", "/api/secrets/GEMINI_KEY", `{"hosts":["*.googleapis.com"]}`)
	if got := s.Config.Load().Secrets["GEMINI_KEY"]; got.Value != val || got.Hosts[0] != "*.googleapis.com" {
		t.Fatalf("update: %+v", got)
	}
	for _, body := range []string{`{"value":"short","hosts":["a.example.com"]}`, `{"value":"` + val + `","hosts":[]}`, `{"value":"` + val + `","hosts":["https://x.com/p"]}`, `{"value":"line\nbreak-value","hosts":["a.example.com"]}`} {
		if w := do("PUT", "/api/secrets/OTHER", body); w.Code != 400 {
			t.Fatalf("expected 400 for %s, got %d", body, w.Code)
		}
	}
	if w := do("PUT", "/api/secrets/bad-name", `{"value":"`+val+`","hosts":["a.example.com"]}`); w.Code != 400 {
		t.Fatal("bad name accepted")
	}
	if w := do("DELETE", "/api/secrets/GEMINI_KEY", ""); w.Code != 200 || len(s.Config.Load().Secrets) != 0 {
		t.Fatalf("delete: %d", w.Code)
	}
}

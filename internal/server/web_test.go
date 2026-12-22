package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":           &fstest.MapFile{Data: []byte("<html>index</html>")},
		"assets/app-abc123.js": &fstest.MapFile{Data: []byte("console.log(1)")},
		"favicon.ico":          &fstest.MapFile{Data: []byte("ico")},
		"nested/page.txt":      &fstest.MapFile{Data: []byte("page")},
		".gitkeep":             &fstest.MapFile{},
		".hidden":              &fstest.MapFile{Data: []byte("secret")},
		".well-known/foo":      &fstest.MapFile{Data: []byte("well-known")},
		"nested/.secret":       &fstest.MapFile{Data: []byte("secret")},
	}
	h := spaHandler(fsys)
	cases := []struct {
		name      string
		method    string
		path      string
		wantCode  int
		wantBody  string
		wantCache string
	}{
		{"root", http.MethodGet, "/", http.StatusOK, "<html>index</html>", "no-cache"},
		{"client route", http.MethodGet, "/some/client/route", http.StatusOK, "<html>index</html>", "no-cache"},
		{"asset", http.MethodGet, "/assets/app-abc123.js", http.StatusOK, "console.log(1)", "public, max-age=31536000, immutable"},
		{"public file", http.MethodGet, "/favicon.ico", http.StatusOK, "ico", ""},
		{"nested public file", http.MethodGet, "/nested/page.txt", http.StatusOK, "page", ""},
		{"gitkeep dotfile", http.MethodGet, "/.gitkeep", http.StatusNotFound, "", ""},
		{"hidden dotfile", http.MethodGet, "/.hidden", http.StatusNotFound, "", ""},
		{"hidden dotdir", http.MethodGet, "/.well-known/foo", http.StatusNotFound, "", ""},
		{"hidden nested dotfile", http.MethodGet, "/nested/.secret", http.StatusNotFound, "", ""},
		{"hidden missing", http.MethodGet, "/.missing", http.StatusNotFound, "", ""},
		{"hidden head", http.MethodHead, "/.hidden", http.StatusNotFound, "", ""},
		{"head", http.MethodHead, "/", http.StatusOK, "", "no-cache"},
		{"api path", http.MethodGet, "/api/nope", http.StatusNotFound, "", ""},
		{"ws path", http.MethodGet, "/ws", http.StatusNotFound, "", ""},
		{"post", http.MethodPost, "/", http.StatusNotFound, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("code %d want %d body %q", rec.Code, tc.wantCode, rec.Body.String())
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Fatalf("body %q want %q", rec.Body.String(), tc.wantBody)
			}
			if (tc.name == "api path" || strings.Contains(tc.name, "hidden") || strings.Contains(tc.name, "dotfile")) && strings.Contains(rec.Body.String(), "<html>") {
				t.Fatalf("%s served index: %q", tc.name, rec.Body.String())
			}
			// Sandboxed pages must not be able to navigate off this origin.
			if got := rec.Header().Get("Content-Security-Policy"); tc.method != http.MethodPost && got != spaCSP {
				t.Fatalf("csp %q", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.wantCache {
				t.Fatalf("cache-control %q want %q", got, tc.wantCache)
			}
		})
	}
}

func TestSPAHandlerNotBuilt(t *testing.T) {
	h := spaHandler(fstest.MapFS{".gitkeep": &fstest.MapFile{}})
	for _, p := range []string{"/", "/some/client/route", "/assets/app.js"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "ui not built") {
			t.Fatalf("%s: code %d body %q", p, rec.Code, rec.Body.String())
		}
	}
}

func TestSPAMuxRouting(t *testing.T) {
	api := (&Server{AccessToken: testAccessToken}).Handler()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("/api/", api)
	mux.Handle("/ws", api)
	mux.Handle("/", spaHandler(fstest.MapFS{
		"index.html":      &fstest.MapFile{Data: []byte("<html>index</html>")},
		"assets/app-1.js": &fstest.MapFile{Data: []byte("js")},
	}))

	cases := []struct {
		name        string
		path        string
		wantCode    int
		wantBody    string
		wantContain string
	}{
		{"root", "/", http.StatusOK, "<html>index</html>", ""},
		{"client route", "/some/client/route", http.StatusOK, "<html>index</html>", ""},
		{"asset", "/assets/app-1.js", http.StatusOK, "js", ""},
		{"unknown api", "/api/nope", http.StatusNotFound, "", `"error"`},
		{"health", "/api/health", http.StatusOK, "{\"status\":\"ok\"}\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+testAccessToken)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("code %d want %d body %q", rec.Code, tc.wantCode, rec.Body.String())
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Fatalf("body %q want %q", rec.Body.String(), tc.wantBody)
			}
			if tc.wantContain != "" && !strings.Contains(rec.Body.String(), tc.wantContain) {
				t.Fatalf("body %q missing %q", rec.Body.String(), tc.wantContain)
			}
			if tc.name == "unknown api" && rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("content-type %q", rec.Header().Get("Content-Type"))
			}
		})
	}
}

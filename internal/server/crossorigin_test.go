package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBlockCrossOrigin(t *testing.T) {
	s := &Server{Origins: []string{"trusted.example.com"}}
	handler := s.blockCrossOrigin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		name    string
		method  string
		headers map[string]string
		allowed bool
	}{
		{"own page", "POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://jammy.example.com"}, true},
		{"own page behind a proxy that rewrites Host", "POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://public.example.net"}, true},
		{"own page over plain HTTP", "POST", map[string]string{"Origin": "http://jammy.example.com"}, true},
		{"app or script", "POST", nil, true},
		{"sibling subdomain", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com"}, false},
		{"another site", "DELETE", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.test"}, false},
		{"another origin, no fetch metadata", "PUT", map[string]string{"Origin": "https://other.example.com"}, false},
		{"sandboxed frame", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "null"}, false},
		{"listed origin", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://trusted.example.com"}, true},
		{"API key from an extension", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "chrome-extension://abc", "Authorization": "Bearer k"}, true},
		{"proxy basic auth is no exemption", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com", "Authorization": "Basic eDp5"}, false},
		{"reading", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com"}, true},
	} {
		r := httptest.NewRequest(tc.method, "http://jammy.example.com/api/sessions", nil)
		for k, v := range tc.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		want := http.StatusForbidden
		if tc.allowed {
			want = http.StatusNoContent
		}
		if w.Code != want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, want)
		}
	}
}

// The protection must cover the real routes, sign-in included.
func TestHandlerRefusesSiblingSubdomain(t *testing.T) {
	ts, _ := newTestServer(t, nil)
	for _, path := range []string{"/api/auth/login", "/api/sessions"} {
		req, err := http.NewRequest("POST", ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Site", "same-site")
		req.Header.Set("Origin", "https://other.example.com")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", path, res.StatusCode)
		}
	}
}

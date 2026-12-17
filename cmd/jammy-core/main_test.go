package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserProxyAddr(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want string
		ok   bool
	}{
		{"default", "", "172.31.0.2:3129", true},
		{"explicit", "172.31.0.2:3130", "172.31.0.2:3130", true},
		{"loopback", "127.0.0.1:3129", "127.0.0.1:3129", true},
		{"empty host", ":3129", "", false},
		{"ipv4 unspecified", "0.0.0.0:3129", "", false},
		{"ipv6 unspecified", "[::]:3129", "", false},
		{"mapped unspecified", "[::ffff:0.0.0.0]:3129", "", false},
		{"missing port", "172.31.0.2", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JAMMY_BROWSER_PROXY_ADDR", tc.env)
			got, err := browserProxyAddr()
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got %q", got)
			}
		})
	}
}

func TestDefaultInternalCIDR(t *testing.T) {
	blocked, err := parseCIDRs(defaultInternalCIDR)
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := internalGuard(blocked, next)
	cases := []struct {
		remote string
		want   int
	}{
		{"172.30.0.2:1234", http.StatusForbidden},
		{"172.30.0.9:54321", http.StatusForbidden},
		{"172.31.0.2:1234", http.StatusForbidden},
		{"172.31.0.9:54321", http.StatusForbidden},
		{"172.32.0.2:1234", http.StatusNoContent},
		{"10.0.0.5:1234", http.StatusNoContent},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.RemoteAddr = tc.remote
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: got %d want %d", tc.remote, rec.Code, tc.want)
		}
	}
}

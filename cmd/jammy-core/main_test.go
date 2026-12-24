package main

import (
	"bytes"
	"crypto/sha256"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/aaronburt/j3/internal/ipc"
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

func TestSessionKey(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	base := sessionKey(master, "token-a")
	if len(base) != sha256.Size {
		t.Fatalf("session key length = %d, want %d", len(base), sha256.Size)
	}
	if rotated := sessionKey(master, "token-b"); bytes.Equal(base, rotated) {
		t.Fatal("session key did not change with access token")
	}
	if other := sessionKey([]byte("fedcba9876543210fedcba9876543210"), "token-a"); bytes.Equal(base, other) {
		t.Fatal("session key did not change with master key")
	}
	if raw := sha256.Sum256(master); bytes.Equal(base, raw[:]) {
		t.Fatal("session key must differ from raw master key digest")
	}
	if bytes.Equal(sessionKey([]byte("ab"), "c"), sessionKey([]byte("a"), "bc")) {
		t.Fatal("session key derivation is not length-safe")
	}
}

func TestParseOrigins(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"comma separated", "a.example,b.example", []string{"a.example", "b.example"}},
		{"trim and drop empties", " jammy.example.com , , other.example ,", []string{"jammy.example.com", "other.example"}},
		{"only separators", " , ,, ", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseOrigins(tc.in); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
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
		{"172.30.0.1:1234", http.StatusNoContent},
		{"172.31.0.1:1234", http.StatusNoContent},
		{"10.0.0.5:1234", http.StatusNoContent},
		{"invalid", http.StatusForbidden},
		{"", http.StatusForbidden},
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

func TestValidateProxyAddr(t *testing.T) {
	t.Setenv("JAMMY_PROXY_ADDR", ":3128")
	if _, err := validateProxyAddr("JAMMY_PROXY_ADDR", "172.30.0.2:3128"); err == nil {
		t.Fatal("expected error for empty host")
	}
	t.Setenv("JAMMY_PROXY_ADDR", "0.0.0.0:3128")
	if _, err := validateProxyAddr("JAMMY_PROXY_ADDR", "172.30.0.2:3128"); err == nil {
		t.Fatal("expected error for unspecified host")
	}
}

func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	for code, want := range map[int]int{200: ipc.HealthOK, 503: ipc.HealthDegraded, 403: ipc.HealthDown} {
		status = code
		if got := healthcheck(":" + port); got != want {
			t.Errorf("%d: got %d, want %d", code, got, want)
		}
	}
	srv.Close()
	if got := healthcheck(":" + port); got != ipc.HealthDown {
		t.Errorf("closed: got %d", got)
	}
}

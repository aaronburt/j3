package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/store"
)

func TestLoginLimiterWindow(t *testing.T) {
	l := newLoginLimiter()
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	for range loginMaxFailures - 1 {
		l.fail("a")
	}
	if blocked, _ := l.blocked("a"); blocked {
		t.Fatal("blocked before reaching the limit")
	}
	l.fail("a")
	blocked, wait := l.blocked("a")
	if !blocked || wait != loginWindow {
		t.Fatalf("blocked=%v wait=%v", blocked, wait)
	}
	if blocked, _ := l.blocked("b"); blocked {
		t.Fatal("another client was blocked")
	}
	now = now.Add(loginWindow)
	if blocked, _ := l.blocked("a"); blocked {
		t.Fatal("still blocked after the window")
	}
}

func TestLoginLimiterSuccessResets(t *testing.T) {
	l := newLoginLimiter()
	for range loginMaxFailures - 1 {
		l.fail("a")
	}
	l.succeed("a")
	l.fail("a")
	if blocked, _ := l.blocked("a"); blocked {
		t.Fatal("success did not reset failures")
	}
}

func TestLoginLimiterBoundedMemory(t *testing.T) {
	l := newLoginLimiter()
	for i := range loginMaxClients + 100 {
		l.fail(strconv.Itoa(i))
	}
	if len(l.clients) > loginMaxClients {
		t.Fatalf("tracking %d clients", len(l.clients))
	}
}

func TestAuthLoginLockout(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	for range loginMaxFailures {
		resp := loginRequest(t, ts, "wrong")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	resp := loginRequest(t, ts, testAccessToken)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("correct token during lockout: status %d", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestAuthBearerLockout(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	get := func(token string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for range loginMaxFailures {
		resp := get("wrong")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	resp := get(testAccessToken)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	// A valid session cookie still works for the same client.
	loginCookieDirect(t, ts)
}

// loginCookieDirect signs a cookie without going through the (locked) login.
func loginCookieDirect(t *testing.T, ts *httptest.Server) {
	t.Helper()
	signer := &Server{SessionKey: testSessionKey}
	c := &http.Cookie{Name: sessionCookieName, Value: signer.signSession(time.Now().Add(time.Hour).Unix(), "")}
	resp := requestWithCookie(t, ts, http.MethodGet, "/api/sessions", c)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cookie during bearer lockout: status %d", resp.StatusCode)
	}
}

func TestAuthLogoutAllRevokesSessions(t *testing.T) {
	ts, st := newServerWithStore(t, &fakeLLM{})
	resp := loginRequest(t, ts, testAccessToken)
	resp.Body.Close()
	first := sessionCookie(t, resp)
	resp = loginRequest(t, ts, testAccessToken)
	resp.Body.Close()
	second := sessionCookie(t, resp)
	legacy := &http.Cookie{Name: sessionCookieName, Value: legacyCookie(time.Now().Add(time.Hour).Unix())}

	for _, c := range []*http.Cookie{first, second, legacy} {
		resp := requestWithCookie(t, ts, http.MethodGet, "/api/sessions", c)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("before revoke: status %d for %q", resp.StatusCode, c.Value)
		}
	}

	resp = requestWithCookie(t, ts, http.MethodPost, "/api/auth/logout-all", first)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout-all: status %d", resp.StatusCode)
	}
	for _, c := range []*http.Cookie{first, second, legacy} {
		resp := requestWithCookie(t, ts, http.MethodGet, "/api/sessions", c)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("after revoke: status %d for %q", resp.StatusCode, c.Value)
		}
	}

	resp = loginRequest(t, ts, testAccessToken)
	resp.Body.Close()
	fresh := sessionCookie(t, resp)
	resp = requestWithCookie(t, ts, http.MethodGet, "/api/sessions", fresh)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new login after revoke: status %d", resp.StatusCode)
	}

	// The epoch survives a restart: a new server on the same store still
	// rejects the revoked cookie and accepts the fresh one.
	restarted := &Server{Store: st, AccessToken: testAccessToken, SessionKey: testSessionKey}
	ts2 := httptest.NewServer(restarted.Handler())
	t.Cleanup(ts2.Close)
	for c, want := range map[*http.Cookie]int{first: http.StatusUnauthorized, fresh: http.StatusOK} {
		resp := requestWithCookie(t, ts2, http.MethodGet, "/api/auth/me", c)
		resp.Body.Close()
		if resp.StatusCode != want && !(want == http.StatusOK && resp.StatusCode == http.StatusNoContent) {
			t.Fatalf("after restart: status %d for %q, want %d", resp.StatusCode, c.Value, want)
		}
	}
}

func TestLegacyCookieValidAtEpochZero(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, SessionKey: testSessionKey}
	if _, ok := s.parseSession(legacyCookie(time.Now().Add(time.Hour).Unix())); !ok {
		t.Fatal("legacy cookie rejected at epoch 0")
	}
	if _, ok := s.parseSession(legacyCookie(time.Now().Add(-time.Hour).Unix())); ok {
		t.Fatal("expired legacy cookie accepted")
	}
}

func legacyCookie(expiry int64) string {
	exp := strconv.FormatInt(expiry, 10)
	return exp + "." + (&Server{SessionKey: testSessionKey}).sessionMAC(exp)
}

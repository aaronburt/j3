package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func loginRequest(t *testing.T, ts *httptest.Server, token string) *http.Response {
	t.Helper()
	resp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"`+token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func sessionCookie(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	t.Fatal("missing session cookie")
	return nil
}

func requestWithCookie(t *testing.T, ts *httptest.Server, method, path string, cookie *http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestAuthRejectsUnauthenticated(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/sessions"},
		{http.MethodPost, "/api/sessions"},
		{http.MethodGet, "/api/settings"},
		{http.MethodPut, "/api/settings"},
		{http.MethodPut, "/api/providers/openai"},
		{http.MethodDelete, "/api/providers/openai"},
		{http.MethodGet, "/api/status"},
		{http.MethodGet, "/ws"},
		{http.MethodGet, "/api/auth/login"},
		{http.MethodGet, "/api/auth/me"},
		{http.MethodPost, "/api/auth/logout"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, ts.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status %d", resp.StatusCode)
			}
			var body map[string]string
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["error"] != "unauthorized" {
				t.Fatalf("body %v", body)
			}
		})
	}
}

func TestAuthLoginWrongToken(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	start := time.Now()
	resp := loginRequest(t, ts, "wrong-token")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Fatalf("returned after %v", elapsed)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "invalid token" {
		t.Fatalf("body %v", body)
	}
	if len(resp.Cookies()) != 0 {
		t.Fatalf("cookies %v", resp.Cookies())
	}
}

func TestAuthLoginRespectsContextCancellation(t *testing.T) {
	srv := &Server{AccessToken: testAccessToken, SessionKey: testSessionKey}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"token":"wrong-token"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.authLogin(rec, req)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(400 * time.Millisecond):
		t.Fatal("handler did not respect context cancellation")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestAuthLoginRejectsInvalidBody(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	cases := []struct {
		name string
		body string
	}{
		{"malformed", `{`},
		{"oversized", `{"token":"` + strings.Repeat("a", 5000) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d", resp.StatusCode)
			}
		})
	}
}

func TestAuthLoginSetsCookie(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	resp := loginRequest(t, ts, testAccessToken)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	c := sessionCookie(t, resp)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	if c.Secure {
		t.Fatalf("cookie unexpectedly Secure: %+v", c)
	}
	if c.MaxAge != int(sessionLifetime/time.Second) {
		t.Fatalf("max-age %d", c.MaxAge)
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 4 || parts[1] != "0" || len(parts[2]) != 16 || len(parts[3]) != 64 {
		t.Fatalf("value %q", c.Value)
	}
	expStr := parts[0]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Now().Add(sessionLifetime).Unix()
	if exp < want-60 || exp > want+60 {
		t.Fatalf("expiry %d want ~%d", exp, want)
	}
}

func TestAuthLoginSecureBehindProxy(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/login", strings.NewReader(`{"token":"`+testAccessToken+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !sessionCookie(t, resp).Secure {
		t.Fatal("expected Secure cookie")
	}
}

func TestAuthCookieAllowsRequests(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	login := loginRequest(t, ts, testAccessToken)
	c := sessionCookie(t, login)
	login.Body.Close()
	resp := requestWithCookie(t, ts, http.MethodGet, "/api/sessions", c)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAuthBearerAllowsRequests(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	cases := []struct {
		name   string
		header string
		status int
	}{
		{"valid", "Bearer " + testAccessToken, http.StatusOK},
		{"wrong", "Bearer wrong-token", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", tc.header)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status %d", resp.StatusCode)
			}
		})
	}
}

func TestAuthTamperedCookie(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	login := loginRequest(t, ts, testAccessToken)
	c := sessionCookie(t, login)
	login.Body.Close()
	expStr, sig, ok := strings.Cut(c.Value, ".")
	if !ok || sig == "" {
		t.Fatalf("value %q", c.Value)
	}
	flipped := []byte(sig)
	if flipped[0] == '0' {
		flipped[0] = '1'
	} else {
		flipped[0] = '0'
	}
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: expStr + "." + string(flipped)})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAuthExpiredCookie(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	signer := &Server{SessionKey: testSessionKey}
	expired := signer.signSession(time.Now().Add(-time.Hour).Unix(), "")
	resp := requestWithCookie(t, ts, http.MethodGet, "/api/sessions", &http.Cookie{Name: sessionCookieName, Value: expired})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAuthLogoutClearsCookie(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	login := loginRequest(t, ts, testAccessToken)
	c := sessionCookie(t, login)
	login.Body.Close()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	cleared := sessionCookie(t, resp)
	if cleared.MaxAge >= 0 {
		t.Fatalf("max-age %d", cleared.MaxAge)
	}
	if cleared.Value != "" {
		t.Fatalf("value %q", cleared.Value)
	}
	if cleared.Path != "/" || !cleared.HttpOnly || cleared.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie %+v", cleared)
	}
}

func TestAuthMe(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	unauth, err := http.Get(ts.URL + "/api/auth/me")
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", unauth.StatusCode)
	}
	login := loginRequest(t, ts, testAccessToken)
	c := sessionCookie(t, login)
	login.Body.Close()
	resp := requestWithCookie(t, ts, http.MethodGet, "/api/auth/me", c)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("authenticated status %d", resp.StatusCode)
	}
}

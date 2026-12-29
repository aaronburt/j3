package server

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
)

const testPassword = "correct horse battery"

type authFixture struct {
	t   *testing.T
	ts  *httptest.Server
	srv *Server
}

func newAuthFixture(t *testing.T) authFixture {
	t.Helper()
	cipher, err := config.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newTestServerWith(t, &fakeLLM{}, func(s *Server) { s.Cipher = cipher })
	return authFixture{t: t, ts: ts, srv: srv}
}

type reply struct {
	status int
	body   map[string]any
	cookie *http.Cookie
}

func (f authFixture) do(method, path, body string, cookie *http.Cookie, headers ...string) reply {
	f.t.Helper()
	req, err := http.NewRequest(method, f.ts.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := reply{status: resp.StatusCode}
	raw, _ := io.ReadAll(resp.Body)
	json.Unmarshal(raw, &out.body)
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			out.cookie = c
		}
	}
	return out
}

func (f authFixture) want(status int, method, path, body string, cookie *http.Cookie, headers ...string) reply {
	f.t.Helper()
	r := f.do(method, path, body, cookie, headers...)
	if r.status != status {
		f.t.Fatalf("%s %s %s = %d %v, want %d", method, path, body, r.status, r.body, status)
	}
	return r
}

func jsonBody(kv ...any) string {
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func bearer(token string) []string { return []string{"Authorization", "Bearer " + token} }

func (f authFixture) tokenSession() *http.Cookie {
	f.t.Helper()
	return f.want(http.StatusNoContent, "POST", "/api/auth/login", jsonBody("token", testAccessToken), nil).cookie
}

// account creates the owner's account and returns a session for it.
func (f authFixture) account() *http.Cookie {
	f.t.Helper()
	c := f.tokenSession()
	f.want(http.StatusNoContent, "PUT", "/api/account", jsonBody("username", "Aaron", "password", testPassword, "current", testAccessToken), c)
	return c
}

func (f authFixture) signIn(username, password, code string) reply {
	f.t.Helper()
	return f.do("POST", "/api/auth/login", jsonBody("username", username, "password", password, "code", code), nil)
}

func TestCreatingAccount(t *testing.T) {
	f := newAuthFixture(t)
	methods := f.want(http.StatusOK, "GET", "/api/auth/methods", "", nil)
	if methods.body["account"] != false || methods.body["passkey"] != false {
		t.Fatalf("methods %v", methods.body)
	}
	c := f.tokenSession()
	create := func(username, password, current string) string {
		return jsonBody("username", username, "password", password, "current", current)
	}
	// It needs a session, not just the access token as a bearer key.
	f.want(http.StatusUnauthorized, "PUT", "/api/account", create("aaron", testPassword, testAccessToken), nil)
	f.want(http.StatusForbidden, "PUT", "/api/account", create("aaron", testPassword, testAccessToken), nil, bearer(testAccessToken)...)
	f.want(http.StatusForbidden, "PUT", "/api/account", create("aaron", testPassword, "nope"), c)
	f.want(http.StatusBadRequest, "PUT", "/api/account", create("aaron", "short", testAccessToken), c)
	f.want(http.StatusBadRequest, "PUT", "/api/account", create("  ", testPassword, testAccessToken), c)
	f.want(http.StatusConflict, "POST", "/api/account/keys", jsonBody("name", "x", "scope", "read", "current", testPassword), c)
	f.want(http.StatusNoContent, "PUT", "/api/account", create("Aaron", testPassword, testAccessToken), c)

	sealed, _, err := f.srv.Store.GetSetting(context.Background(), accountSetting)
	if err != nil || strings.Contains(string(sealed), "Aaron") || strings.Contains(string(sealed), testPassword) {
		t.Fatalf("account stored unsealed: %q %v", sealed, err)
	}
	if f.want(http.StatusOK, "GET", "/api/auth/methods", "", nil).body["account"] != true {
		t.Fatal("account not reported")
	}
	// Existing sessions survive, and the access token carries on as a key
	// that can no longer sign in.
	f.want(http.StatusNoContent, "GET", "/api/auth/me", "", c)
	f.want(http.StatusOK, "GET", "/api/sessions", "", nil, bearer(testAccessToken)...)
	f.want(http.StatusForbidden, "POST", "/api/auth/login", jsonBody("token", testAccessToken), nil)
	f.want(http.StatusUnauthorized, "POST", "/api/auth/login", jsonBody("username", "Aaron", "password", "not the password"), nil)
	f.want(http.StatusUnauthorized, "POST", "/api/auth/login", jsonBody("username", "someone", "password", testPassword), nil)
	if r := f.signIn(" aaron ", testPassword, ""); r.status != http.StatusNoContent || r.cookie == nil {
		t.Fatalf("sign in %d %v", r.status, r.body)
	}

	view := f.want(http.StatusOK, "GET", "/api/account", "", c).body
	if view["username"] != "Aaron" || len(view["keys"].([]any)) != 1 || len(view["devices"].([]any)) != 2 {
		t.Fatalf("account %v", view)
	}
}

func TestChangingPasswordEndsOtherSessions(t *testing.T) {
	f := newAuthFixture(t)
	mine := f.account()
	other := f.signIn("aaron", testPassword, "").cookie
	next := "an entirely new passphrase"
	change := func(current string) string {
		return jsonBody("username", "aaron", "password", next, "current", current)
	}
	// The access token is only an API key now, so it cannot confirm.
	f.want(http.StatusForbidden, "PUT", "/api/account", change(testAccessToken), mine)
	fresh := f.want(http.StatusNoContent, "PUT", "/api/account", change(testPassword), mine).cookie
	f.want(http.StatusNoContent, "GET", "/api/auth/me", "", fresh)
	f.want(http.StatusUnauthorized, "GET", "/api/auth/me", "", other)
	f.want(http.StatusUnauthorized, "GET", "/api/auth/me", "", mine)
	if r := f.signIn("aaron", testPassword, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("old password = %d", r.status)
	}
	if r := f.signIn("aaron", next, ""); r.status != http.StatusNoContent {
		t.Fatalf("new password = %d %v", r.status, r.body)
	}
}

func TestTOTP(t *testing.T) {
	f := newAuthFixture(t)
	c := f.account()
	f.want(http.StatusForbidden, "POST", "/api/account/totp", jsonBody("current", "nope"), c)
	setup := f.want(http.StatusOK, "POST", "/api/account/totp", jsonBody("current", testPassword), c).body
	secret := setup["secret"].(string)
	if u, err := url.Parse(setup["uri"].(string)); err != nil || u.Scheme != "otpauth" || u.Query().Get("secret") != secret {
		t.Fatalf("uri %v", setup["uri"])
	}
	// Not asked for until confirmed.
	if r := f.signIn("aaron", testPassword, ""); r.status != http.StatusNoContent {
		t.Fatalf("sign in before confirming = %d", r.status)
	}
	f.want(http.StatusBadRequest, "PUT", "/api/account/totp", jsonBody("code", "000000x"), c)
	step := time.Now().Unix() / totpPeriod
	confirmed := f.want(http.StatusOK, "PUT", "/api/account/totp", jsonBody("code", totpCode(secret, step-1)), c).body
	codes := confirmed["recovery_codes"].([]any)
	if len(codes) != recoveryCodeCount {
		t.Fatalf("codes %v", codes)
	}

	if r := f.signIn("aaron", testPassword, ""); r.status != http.StatusUnauthorized || r.body["code_required"] != true {
		t.Fatalf("no code = %d %v", r.status, r.body)
	}
	if r := f.signIn("aaron", testPassword, totpCode(secret, step-1)); r.status != http.StatusUnauthorized {
		t.Fatalf("replayed code = %d", r.status)
	}
	if r := f.signIn("aaron", testPassword, totpCode(secret, step)); r.status != http.StatusNoContent {
		t.Fatalf("code = %d %v", r.status, r.body)
	}
	recovery := strings.ToUpper(codes[0].(string))
	if r := f.signIn("aaron", testPassword, recovery); r.status != http.StatusNoContent {
		t.Fatalf("recovery code = %d %v", r.status, r.body)
	}
	if r := f.signIn("aaron", testPassword, recovery); r.status != http.StatusUnauthorized {
		t.Fatalf("reused recovery code = %d", r.status)
	}
	view := f.want(http.StatusOK, "GET", "/api/account", "", c).body
	if view["totp"] != true || view["recovery_codes_left"] != float64(recoveryCodeCount-1) {
		t.Fatalf("account %v", view)
	}
	f.want(http.StatusNoContent, "DELETE", "/api/account/totp", jsonBody("current", testPassword), c)
	if r := f.signIn("aaron", testPassword, ""); r.status != http.StatusNoContent {
		t.Fatalf("after turning off = %d %v", r.status, r.body)
	}
}

// The RFC 6238 appendix B values for SHA-1, cut to six digits.
func TestTOTPVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		if got := totpCode(secret, at/totpPeriod); got != want {
			t.Errorf("totp(%d) = %s, want %s", at, got, want)
		}
	}
}

func TestAPIKeys(t *testing.T) {
	f := newAuthFixture(t)
	c := f.account()
	create := func(name, scope string, days int) (string, string) {
		r := f.want(http.StatusOK, "POST", "/api/account/keys", jsonBody("name", name, "scope", scope, "expires_days", days, "current", testPassword), c)
		return r.body["id"].(string), r.body["key"].(string)
	}
	f.want(http.StatusBadRequest, "POST", "/api/account/keys", jsonBody("name", "x", "scope", "root", "current", testPassword), c)
	f.want(http.StatusForbidden, "POST", "/api/account/keys", jsonBody("name", "x", "scope", "full", "current", "nope"), c)
	_, full := create("script", scopeFull, 0)
	chatID, chat := create("shortcut", scopeChat, 30)
	_, read := create("widget", scopeRead, 0)

	for _, tc := range []struct {
		key, method, path string
		want              int
	}{
		{read, "GET", "/api/sessions", 200},
		{read, "POST", "/api/sessions", 403},
		{read, "POST", "/api/transcribe", 403},
		{chat, "POST", "/api/transcribe", 503},
		{read, "GET", "/ws", 403},
		{read, "GET", "/api/account", 403},
		{chat, "POST", "/api/sessions", 201},
		{chat, "PUT", "/api/settings", 403},
		{chat, "POST", "/api/approvals/x", 403},
		{chat, "GET", "/api/account", 403},
		{chat, "DELETE", "/api/sessions/x", 403},
		{full, "PUT", "/api/soul", 400},
		{full, "GET", "/api/account", 403},
		{full, "POST", "/api/account/keys", 403},
		{full, "DELETE", "/api/account/devices/x", 403},
	} {
		f.want(tc.want, tc.method, tc.path, "", nil, bearer(tc.key)...)
	}

	list := f.want(http.StatusOK, "GET", "/api/account", "", c).body["keys"].([]any)
	if len(list) != 4 {
		t.Fatalf("keys %v", list)
	}
	for _, k := range list {
		if _, leaked := k.(map[string]any)["key"]; leaked {
			t.Fatalf("list shows a key: %v", k)
		}
	}

	rotated := f.want(http.StatusOK, "POST", "/api/account/keys/"+chatID+"/rotate", jsonBody("current", testPassword), c).body
	if left := rotated["expires_at"].(float64) - float64(time.Now().Unix()); left < 29*86400 {
		t.Fatalf("expiry not renewed: %v", rotated)
	}
	f.want(http.StatusUnauthorized, "GET", "/api/sessions", "", nil, bearer(chat)...)
	f.want(http.StatusOK, "GET", "/api/sessions", "", nil, bearer(rotated["key"].(string))...)
	f.want(http.StatusNoContent, "DELETE", "/api/account/keys/"+chatID, "", c)
	f.want(http.StatusNotFound, "DELETE", "/api/account/keys/"+chatID, "", c)
	f.want(http.StatusUnauthorized, "GET", "/api/sessions", "", nil, bearer(rotated["key"].(string))...)

	// The original access token can be revoked like any other key.
	for _, k := range list {
		if m := k.(map[string]any); m["name"] == "Access key" {
			f.want(http.StatusNoContent, "DELETE", "/api/account/keys/"+m["id"].(string), "", c)
		}
	}
	f.want(http.StatusUnauthorized, "GET", "/api/sessions", "", nil, bearer(testAccessToken)...)

	ctx := context.Background()
	k, err := f.srv.Store.APIKeyByHash(ctx, hashKey(full))
	if err != nil {
		t.Fatal(err)
	}
	k.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	if err := f.srv.Store.RotateAPIKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	f.want(http.StatusUnauthorized, "GET", "/api/sessions", "", nil, bearer(full)...)
}

func TestDevices(t *testing.T) {
	f := newAuthFixture(t)
	mine := f.account()
	app := f.want(http.StatusNoContent, "POST", "/api/auth/login", jsonBody("username", "aaron", "password", testPassword), nil,
		"User-Agent", "JammyAndroid/1.0 (Pixel 8)").cookie
	devices := f.want(http.StatusOK, "GET", "/api/account", "", mine).body["devices"].([]any)
	var appID string
	for _, d := range devices {
		m := d.(map[string]any)
		if m["name"] == "Jammy app on Pixel 8" && m["method"] == "password" && m["current"] == false {
			appID = m["id"].(string)
		}
	}
	if len(devices) != 2 || appID == "" {
		t.Fatalf("devices %v", devices)
	}
	f.want(http.StatusNoContent, "DELETE", "/api/account/devices/"+appID, "", mine)
	f.want(http.StatusUnauthorized, "GET", "/api/auth/me", "", app)
	f.want(http.StatusNoContent, "GET", "/api/auth/me", "", mine)
	// Logging out removes the device.
	f.want(http.StatusNoContent, "POST", "/api/auth/logout", "", mine)
	f.want(http.StatusUnauthorized, "GET", "/api/auth/me", "", mine)
}

func TestOldCookieIsGivenADevice(t *testing.T) {
	f := newAuthFixture(t)
	old := &http.Cookie{Name: sessionCookieName, Value: f.srv.signSession(time.Now().Add(time.Hour).Unix(), "")}
	adopted := f.want(http.StatusNoContent, "POST", "/api/auth/refresh", "", old).cookie
	if adopted == nil || len(strings.Split(adopted.Value, ".")) != 4 {
		t.Fatalf("cookie %v", adopted)
	}
	devices, err := f.srv.Store.ListDevices(context.Background(), time.Now().Unix())
	if err != nil || len(devices) != 1 {
		t.Fatalf("devices %v %v", devices, err)
	}
}

func TestSignInAlert(t *testing.T) {
	alerts := make(chan string, 8)
	ntfy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		alerts <- string(b)
	}))
	defer ntfy.Close()
	f := newAuthFixture(t)
	next := cloneRuntime(f.srv.Config.Load())
	next.Notify.URL = ntfy.URL
	f.srv.Config.Store(next)

	expect := func() {
		t.Helper()
		select {
		case body := <-alerts:
			if !strings.Contains(body, "New sign-in with access key on Firefox on Linux") {
				t.Fatalf("alert %q", body)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no alert")
		}
	}
	signIn := func(known *http.Cookie) *http.Cookie {
		t.Helper()
		req, _ := http.NewRequest("POST", f.ts.URL+"/api/auth/login", strings.NewReader(jsonBody("token", testAccessToken)))
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
		if known != nil {
			req.AddCookie(known)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		for _, c := range resp.Cookies() {
			if c.Name == knownCookieName {
				return c
			}
		}
		t.Fatal("no known-device cookie")
		return nil
	}
	known := signIn(nil)
	expect()
	signIn(known)
	select {
	case body := <-alerts:
		t.Fatalf("alerted for a known browser: %q", body)
	case <-time.After(300 * time.Millisecond):
	}
	// The cookie alone signs nobody in.
	f.want(http.StatusUnauthorized, "GET", "/api/sessions", "", known)
}

func TestPasswordGuessLimit(t *testing.T) {
	f := newAuthFixture(t)
	f.account()
	// The overall cap holds even when every guess comes from a new address.
	f.srv.passwordFailures.max = 3
	handler := f.srv.Handler()
	from := func(addr, password string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(jsonBody("username", "aaron", "password", password)))
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, addr := range []string{"10.0.0.1:1", "10.0.0.2:1", "10.0.0.3:1"} {
		if code := from(addr, "a wrong password"); code != http.StatusUnauthorized {
			t.Fatalf("wrong guess = %d", code)
		}
	}
	if code := from("10.0.0.4:1", testPassword); code != http.StatusTooManyRequests {
		t.Fatalf("over the cap = %d, want 429", code)
	}
}

func TestResetLogin(t *testing.T) {
	f := newAuthFixture(t)
	c := f.account()
	if err := ResetLogin(context.Background(), f.srv.Store); err != nil {
		t.Fatal(err)
	}
	if f.want(http.StatusOK, "GET", "/api/auth/methods", "", nil).body["account"] != false {
		t.Fatal("account survived the reset")
	}
	f.want(http.StatusNoContent, "POST", "/api/auth/login", jsonBody("token", testAccessToken), nil)
	devices := f.want(http.StatusOK, "GET", "/api/account", "", f.tokenSession()).body["devices"].([]any)
	if len(devices) != 2 {
		t.Fatalf("devices %v", devices)
	}
	// The running server still holds the old epoch; the device is gone anyway.
	f.want(http.StatusUnauthorized, "GET", "/api/auth/me", "", c)
}

func TestRevokingAKeyClosesItsSocket(t *testing.T) {
	f := newAuthFixture(t)
	c := f.account()
	made := f.want(http.StatusOK, "POST", "/api/account/keys", jsonBody("name", "phone", "scope", "chat", "current", testPassword), c).body
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(f.ts.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + made["key"].(string)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	// A chat key cannot open the terminal or answer approvals.
	for _, kind := range []string{"pty_attach", "approval_reply"} {
		if err := wsjson.Write(ctx, conn, clientMessage{Type: kind, ID: "t", ToolCallID: "x", Approve: true}); err != nil {
			t.Fatal(err)
		}
		var event agent.Event
		if err := wsjson.Read(ctx, conn, &event); err != nil || event.Type != "error" {
			t.Fatalf("%s: %+v %v", kind, event, err)
		}
	}
	f.want(http.StatusNoContent, "DELETE", "/api/account/keys/"+made["id"].(string), "", c)
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "session_watch", SessionID: "x"}); err != nil {
		t.Fatal(err)
	}
	var event agent.Event
	err = wsjson.Read(ctx, conn, &event)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("socket stayed open: %+v %v", event, err)
	}
}

func TestPasskeyOriginRules(t *testing.T) {
	f := newAuthFixture(t)
	f.srv.Origins = []string{"jammy.example.com"}
	f.account()
	options := func(origin string) reply {
		return f.do("POST", "/api/auth/passkey/options", "", nil, "Origin", origin)
	}
	ok := options("https://jammy.example.com")
	if ok.status != http.StatusOK {
		t.Fatalf("allowed origin = %d %v", ok.status, ok.body)
	}
	key := ok.body["publicKey"].(map[string]any)
	if key["rpId"] != "jammy.example.com" || key["userVerification"] != "required" {
		t.Fatalf("options %v", key)
	}
	// A foreign origin does not get as far as the passkey handler, which
	// refuses it too.
	if r := options("https://evil.example.com"); r.status != http.StatusForbidden {
		t.Errorf("foreign origin = %d %v", r.status, r.body)
	}
	foreign := httptest.NewRequest("POST", f.ts.URL+"/api/auth/passkey/options", nil)
	foreign.Header.Set("Origin", "https://evil.example.com")
	if _, err := f.srv.relyingParty(foreign); err == nil {
		t.Error("relying party accepted a foreign origin")
	}
	for _, origin := range []string{"", "http://jammy.example.com", f.ts.URL} {
		if r := options(origin); r.status != http.StatusBadRequest {
			t.Errorf("origin %q = %d %v", origin, r.status, r.body)
		}
	}
	// An attempt is used once, whatever its outcome.
	body := jsonBody("id", ok.body["id"], "credential", map[string]any{})
	f.want(http.StatusUnauthorized, "POST", "/api/auth/passkey/login", body, nil, "Origin", "https://jammy.example.com")
	if _, found := f.srv.takeCeremony(ok.body["id"].(string)); found {
		t.Fatal("attempt kept")
	}
}

func TestDeviceName(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Edg/140.0":                   "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 16; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36":                             "Chrome on Android",
		"JammyAndroid/1.2 (Pixel 9\n<b>)": "Jammy app on Pixel 9<b>",
		"curl/8.5.0":                      "curl",
		"":                                "Unknown device",
	} {
		if got := deviceName(ua); got != want {
			t.Errorf("deviceName(%q) = %q, want %q", ua, got, want)
		}
	}
}

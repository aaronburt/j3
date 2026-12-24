package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/store"
)

const (
	sessionCookieName = "jammy_session"
	// knownCookieName marks a browser that has signed in before, so that only
	// sign-ins from somewhere new raise an alert. It grants nothing.
	knownCookieName = "jammy_known"
	sessionLifetime = 30 * 24 * time.Hour
	knownLifetime   = 365 * 24 * time.Hour
	// How stale a device's or key's "last seen" may get before it is written.
	touchInterval = time.Minute
)

const sessionEpochSetting = "auth_session_epoch"

// What a request may do. A signed-in browser or app has scopeFull; an API key
// has the scope it was made with.
const (
	scopeFull = "full"
	scopeChat = "chat"
	scopeRead = "read"
)

// principal is who a request was authenticated as.
type principal struct {
	session bool // a session cookie, not a bearer key
	device  string
	scope   string
}

type principalKey struct{}

func principalFrom(ctx context.Context) principal {
	p, _ := ctx.Value(principalKey{}).(principal)
	return p
}

// allows reports whether p may make the request. Managing how the owner signs
// in takes a session: no API key, whatever its scope, can do it.
func (p principal) allows(method, path string) bool {
	if path == "/api/account" || strings.HasPrefix(path, "/api/account/") {
		return p.session
	}
	if p.scope == scopeFull || path == "/api/auth/logout" || path == "/api/auth/refresh" {
		return true
	}
	if (method == http.MethodGet || method == http.MethodHead) && path != "/ws" {
		return true
	}
	if p.scope != scopeChat {
		return false
	}
	switch {
	case path == "/ws":
		return true
	case method == http.MethodPost:
		return path == "/api/sessions" || path == "/api/uploads" || path == "/api/speech" || path == "/api/transcribe"
	case method == http.MethodPatch:
		id, ok := strings.CutPrefix(path, "/api/sessions/")
		return ok && !strings.Contains(id, "/")
	}
	return false
}

func publicRoute(method, path string) bool {
	switch method {
	case http.MethodGet:
		return path == "/api/auth/methods"
	case http.MethodPost:
		return path == "/api/auth/login" || path == "/api/auth/passkey/options" || path == "/api/auth/passkey/login"
	}
	return false
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicRoute(r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		p, ok, err := s.authenticate(w, r)
		switch {
		case err != nil:
			// Not 401: a failing database must not sign every client out.
			writeInternal(w, "could not check the session", err)
		case !ok && w.Header().Get("Retry-After") != "":
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts"})
		case !ok:
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		case !p.allows(r.Method, r.URL.Path):
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "this API key is not allowed to do that"})
		default:
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
		}
	})
}

// authenticate accepts a valid session cookie or bearer key. Bearer keys are
// guessable over any endpoint, so failed ones count towards the same
// per-client limit as failed logins; a locked-out client gets Retry-After set.
// An error means the database could not say either way.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (principal, bool, error) {
	var cookieErr error
	if c, err := r.Cookie(sessionCookieName); err == nil {
		p, ok, err := s.cookiePrincipal(r.Context(), c.Value)
		if ok {
			return p, true, nil
		}
		cookieErr = err
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return principal{}, false, cookieErr
	}
	key := clientKey(r)
	if blocked, wait := s.limiter().blocked(key); blocked {
		setRetryAfter(w, wait)
		return principal{}, false, nil
	}
	p, ok, err := s.bearerPrincipal(r.Context(), token)
	if !ok && err == nil {
		s.limiter().fail(key)
	}
	return p, ok, err
}

func hashKey(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// bearerPrincipal looks the token up among the API keys. Until a username and
// password exist, JAMMY_ACCESS_TOKEN also works; creating them turns it into
// one of those keys, which can then be rotated or revoked.
func (s *Server) bearerPrincipal(ctx context.Context, token string) (principal, bool, error) {
	if s.Store != nil {
		k, err := s.Store.APIKeyByHash(ctx, hashKey(token))
		switch {
		case err == nil:
			now := time.Now()
			if k.ExpiresAt != 0 && k.ExpiresAt <= now.Unix() {
				return principal{}, false, nil
			}
			if now.Unix()-k.LastUsedAt >= int64(touchInterval/time.Second) {
				if err := s.Store.TouchAPIKey(ctx, k.ID, now.Unix()); err != nil {
					log.Printf("auth: recording key use: %v", err)
				}
			}
			return principal{scope: k.Scope}, true, nil
		case !errors.Is(err, store.ErrNotFound):
			return principal{}, false, err
		}
	}
	if !s.validToken(token) {
		return principal{}, false, nil
	}
	exists, err := s.accountExists(ctx)
	if err != nil || exists {
		return principal{}, false, err
	}
	return principal{scope: scopeFull}, true, nil
}

// stillAuthorized rechecks a long-lived request, such as an open WebSocket, so
// that revoking its device or key ends it.
func (s *Server) stillAuthorized(r *http.Request) bool {
	ctx := context.WithoutCancel(r.Context())
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if _, ok, _ := s.cookiePrincipal(ctx, c.Value); ok {
			return true
		}
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	_, ok, _ = s.bearerPrincipal(ctx, token)
	return ok
}

func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
}

func (s *Server) limiter() *loginLimiter {
	s.authOnce.Do(s.initAuth)
	return s.logins
}

func (s *Server) epoch() int64 {
	s.authOnce.Do(s.initAuth)
	return s.sessionEpoch.Load()
}

func (s *Server) initAuth() {
	if s.logins == nil {
		s.logins = newLoginLimiter()
	}
	if s.passwordFailures == nil {
		s.passwordFailures = newLoginLimiter()
		s.passwordFailures.max = passwordMaxFailures
	}
	if s.Store == nil {
		return
	}
	raw, _, err := s.Store.GetSetting(context.Background(), sessionEpochSetting)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		log.Printf("auth: loading session epoch: %v", err)
	default:
		if n, perr := strconv.ParseInt(string(raw), 10, 64); perr == nil {
			s.sessionEpoch.Store(n)
		}
	}
}

func (s *Server) validToken(candidate string) bool {
	if s.AccessToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare(hashKey(candidate), hashKey(s.AccessToken)) == 1
}

// Session cookies are "<expiry>.<epoch>.<device>.<hmac>", signed over all but
// the last part. A cookie is good while its device row exists and the stored
// epoch ("log out everywhere") is unchanged. Cookies issued before devices
// were recorded are "<expiry>.<epoch>.<hmac>", or "<expiry>.<hmac>" from
// before epochs (which counts as epoch 0); they stay valid and are given a
// device the next time the client checks in.
func (s *Server) signSession(expiry int64, device string) string {
	payload := strconv.FormatInt(expiry, 10) + "." + strconv.FormatInt(s.epoch(), 10)
	if device != "" {
		payload += "." + device
	}
	return payload + "." + s.sessionMAC(payload)
}

func (s *Server) sessionMAC(payload string) string {
	mac := hmac.New(sha256.New, s.SessionKey)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// parseSession checks a cookie's signature, expiry and epoch and returns the
// device it names, which is empty for cookies from before devices existed.
func (s *Server) parseSession(value string) (device string, ok bool) {
	if len(s.SessionKey) == 0 {
		return "", false
	}
	cut := strings.LastIndexByte(value, '.')
	if cut < 0 {
		return "", false
	}
	payload, sigHex := value[:cut], value[cut+1:]
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return "", false
	}
	want, _ := hex.DecodeString(s.sessionMAC(payload))
	if !hmac.Equal(sig, want) {
		return "", false
	}
	parts := strings.Split(payload, ".")
	if len(parts) > 3 {
		return "", false
	}
	expiry, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || expiry <= time.Now().Unix() {
		return "", false
	}
	epoch := int64(0)
	if len(parts) > 1 {
		if epoch, err = strconv.ParseInt(parts[1], 10, 64); err != nil {
			return "", false
		}
	}
	if epoch != s.epoch() {
		return "", false
	}
	if len(parts) == 3 {
		device = parts[2]
	}
	return device, true
}

func (s *Server) cookiePrincipal(ctx context.Context, value string) (principal, bool, error) {
	device, ok := s.parseSession(value)
	if !ok {
		return principal{}, false, nil
	}
	p := principal{session: true, device: device, scope: scopeFull}
	if device == "" || s.Store == nil {
		return p, true, nil
	}
	d, err := s.Store.GetDevice(ctx, device)
	if errors.Is(err, store.ErrNotFound) {
		return principal{}, false, nil
	}
	if err != nil {
		return principal{}, false, err
	}
	now := time.Now().Unix()
	if now-d.LastSeenAt >= int64(touchInterval/time.Second) {
		if err := s.Store.TouchDevice(ctx, d.ID, now, d.ExpiresAt); err != nil {
			log.Printf("auth: recording device use: %v", err)
		}
	}
	return p, true, nil
}

type signInRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
	// Code is a TOTP code or a recovery code, when two-factor sign-in is on.
	Code string `json:"code"`
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var req signInRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Username != "" || req.Password != "" {
		s.passwordSignIn(w, r, req)
		return
	}
	key := clientKey(r)
	if blocked, wait := s.limiter().blocked(key); blocked {
		writeLockedOut(w, wait)
		return
	}
	if !s.tryTokenSignIn(w, r, key, req.Token) {
		// Outside accountMu, so that a guesser cannot queue the owner.
		delayFailure(r)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
	}
}

// tryTokenSignIn writes the response itself unless the token is wrong. It holds
// accountMu until the session exists, so that a sign-in with the access token
// cannot slip in while the account is being created.
func (s *Server) tryTokenSignIn(w http.ResponseWriter, r *http.Request, key, token string) (handled bool) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	account, err := s.loadAccount(r.Context())
	if err != nil {
		log.Printf("auth: loading account: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
		return true
	}
	if account != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Sign in with your username and password. The access key now works as an API key only."})
		return true
	}
	if !s.validToken(token) {
		s.limiter().fail(key)
		return false
	}
	s.limiter().succeed(key)
	s.finishSignIn(w, r, "access key")
	return true
}

func delayFailure(r *http.Request) {
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-r.Context().Done():
	case <-timer.C:
	}
}

// startSession records a device and sets its cookie.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, method string) error {
	now := time.Now()
	device := ""
	if s.Store != nil {
		device = newID()
		if err := s.Store.AddDevice(r.Context(), store.Device{
			ID: device, Name: deviceName(r.UserAgent()), Method: method,
			CreatedAt: now.Unix(), LastSeenAt: now.Unix(), ExpiresAt: now.Add(sessionLifetime).Unix(),
		}); err != nil {
			return err
		}
	}
	s.setSessionCookie(w, r, device)
	return nil
}

// finishSignIn answers a successful sign-in, and alerts the owner when it came
// from a browser or app that has not signed in before.
func (s *Server) finishSignIn(w http.ResponseWriter, r *http.Request, method string) {
	if err := s.startSession(w, r, method); err != nil {
		log.Printf("auth: starting session: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
		return
	}
	known := s.sessionMAC("known." + strconv.FormatInt(s.epoch(), 10))
	if c, err := r.Cookie(knownCookieName); (err != nil || !hmac.Equal([]byte(c.Value), []byte(known))) && s.Config != nil {
		s.notify("Jammy: new sign-in",
			"New sign-in with "+method+" on "+deviceName(r.UserAgent())+". If it wasn't you, change your password and log out everywhere.",
			"devices")
		s.addNotice(store.Notice{Key: "sign_in:" + newID(), Kind: "sign_in", Title: deviceName(r.UserAgent())})
	}
	http.SetCookie(w, authCookie(r, knownCookieName, known, time.Now().Add(knownLifetime), int(knownLifetime/time.Second)))
	w.WriteHeader(http.StatusNoContent)
}

func authCookie(r *http.Request, name, value string, expires time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, device string) {
	expiry := time.Now().Add(sessionLifetime)
	http.SetCookie(w, authCookie(r, sessionCookieName, s.signSession(expiry.Unix(), device), expiry, int(sessionLifetime/time.Second)))
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, authCookie(r, sessionCookieName, "", time.Unix(0, 0), -1))
}

// authRefresh reissues a valid session cookie, so that an app used at least
// once a month stays signed in without keeping a password. It takes the cookie
// only, and ending the session still ends it.
func (s *Server) authRefresh(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	if !p.session {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if p.device == "" {
		s.adoptSession(w, r)
	} else {
		if s.Store != nil {
			now := time.Now()
			if err := s.Store.TouchDevice(r.Context(), p.device, now.Unix(), now.Add(sessionLifetime).Unix()); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not refresh"})
				return
			}
		}
		s.setSessionCookie(w, r, p.device)
	}
	w.WriteHeader(http.StatusNoContent)
}

// adoptSession gives a cookie from before devices were recorded a device, so
// that it shows in the list. A failure leaves the old cookie working.
func (s *Server) adoptSession(w http.ResponseWriter, r *http.Request) {
	if err := s.startSession(w, r, "earlier sign-in"); err != nil {
		log.Printf("auth: recording device: %v", err)
	}
}

func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	if p := principalFrom(r.Context()); p.session && p.device == "" {
		s.adoptSession(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if p := principalFrom(r.Context()); p.device != "" && s.Store != nil {
		if err := s.Store.DeleteDevice(r.Context(), p.device); err != nil && !errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not log out"})
			return
		}
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// authLogoutAll ends every session, including the caller's. API keys keep
// working: revoke those one by one.
func (s *Server) authLogoutAll(w http.ResponseWriter, r *http.Request) {
	if err := s.revokeSessions(r.Context(), ""); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke sessions"})
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// revokeSessions ends every session but the device to keep, which may be
// empty. The new epoch also ends cookies that name no device, so a kept
// device needs its cookie reissued.
func (s *Server) revokeSessions(ctx context.Context, keep string) error {
	s.authOnce.Do(s.initAuth)
	s.epochMu.Lock()
	defer s.epochMu.Unlock()
	next := s.sessionEpoch.Load() + 1
	if s.Store != nil {
		if err := s.Store.DeleteDevicesExcept(ctx, keep); err != nil {
			return err
		}
		if err := s.Store.SetSetting(ctx, sessionEpochSetting, []byte(strconv.FormatInt(next, 10)), false); err != nil {
			return err
		}
	}
	s.sessionEpoch.Store(next)
	return nil
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// deviceName describes a client from its User-Agent. Only fixed words and a
// sanitised phone model come out of it.
func deviceName(ua string) string {
	if rest, ok := strings.CutPrefix(ua, "JammyAndroid"); ok {
		_, model, _ := strings.Cut(rest, "(")
		model, _, _ = strings.Cut(model, ")")
		if model = cleanName(model, 40); model != "" {
			return "Jammy app on " + model
		}
		return "Jammy app"
	}
	pick := func(pairs ...string) string {
		for i := 0; i+1 < len(pairs); i += 2 {
			if strings.Contains(ua, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	browser := pick("Edg/", "Edge", "OPR/", "Opera", "Firefox/", "Firefox", "FxiOS/", "Firefox",
		"CriOS/", "Chrome", "Chrome/", "Chrome", "Safari/", "Safari", "okhttp/", "Android app", "curl/", "curl")
	system := pick("Android", "Android", "iPhone", "iPhone", "iPad", "iPad", "Windows", "Windows",
		"Mac OS X", "Mac", "CrOS", "ChromeOS", "Linux", "Linux")
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "":
		return browser
	case system != "":
		return system
	}
	return "Unknown device"
}

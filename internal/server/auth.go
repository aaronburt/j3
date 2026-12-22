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
	sessionLifetime   = 30 * 24 * time.Hour
)

const sessionEpochSetting = "auth_session_epoch"

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/auth/login" {
			next.ServeHTTP(w, r)
			return
		}
		if s.authenticated(w, r) {
			next.ServeHTTP(w, r)
			return
		}
		if w.Header().Get("Retry-After") != "" {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	})
}

// authenticated accepts a valid session cookie or bearer token. Bearer tokens
// are guessable over any endpoint, so failed ones count towards the same
// per-client limit as failed logins; a locked-out client gets Retry-After set.
func (s *Server) authenticated(w http.ResponseWriter, r *http.Request) bool {
	if c, err := r.Cookie(sessionCookieName); err == nil && s.validSession(c.Value) {
		return true
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	key := clientKey(r)
	if blocked, wait := s.limiter().blocked(key); blocked {
		setRetryAfter(w, wait)
		return false
	}
	if s.validToken(token) {
		return true
	}
	s.limiter().fail(key)
	return false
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
	a := sha256.Sum256([]byte(candidate))
	b := sha256.Sum256([]byte(s.AccessToken))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// Session cookies are "<expiry>.<epoch>.<hmac>", signed over "<expiry>.<epoch>".
// Bumping the stored epoch ("log out everywhere") invalidates every cookie
// issued before it. Cookies from before epochs existed are "<expiry>.<hmac>"
// and count as epoch 0, so they stay valid until the first bump.
func (s *Server) signSession(expiry int64) string {
	payload := strconv.FormatInt(expiry, 10) + "." + strconv.FormatInt(s.epoch(), 10)
	return payload + "." + s.sessionMAC(payload)
}

func (s *Server) sessionMAC(payload string) string {
	mac := hmac.New(sha256.New, s.SessionKey)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) validSession(value string) bool {
	if len(s.SessionKey) == 0 {
		return false
	}
	var expStr, epochStr, sigHex, payload string
	switch parts := strings.Split(value, "."); len(parts) {
	case 2:
		expStr, epochStr, sigHex = parts[0], "0", parts[1]
		payload = expStr
	case 3:
		expStr, epochStr, sigHex = parts[0], parts[1], parts[2]
		payload = expStr + "." + epochStr
	default:
		return false
	}
	expiry, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || expiry <= time.Now().Unix() {
		return false
	}
	epoch, err := strconv.ParseInt(epochStr, 10, 64)
	if err != nil || epoch != s.epoch() {
		return false
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	want, _ := hex.DecodeString(s.sessionMAC(payload))
	return hmac.Equal(sig, want)
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	key := clientKey(r)
	if blocked, wait := s.limiter().blocked(key); blocked {
		setRetryAfter(w, wait)
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts, try again later"})
		return
	}
	if !s.validToken(req.Token) {
		s.limiter().fail(key)
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
		return
	}
	s.limiter().succeed(key)
	s.setSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// authRefresh reissues a valid session cookie, so that an app used at least
// once a month stays signed in without keeping the access token. It takes the
// cookie only, and "log out everywhere" still ends the session.
func (s *Server) authRefresh(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || !s.validSession(c.Value) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	s.setSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request) {
	expiry := time.Now().Add(sessionLifetime)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signSession(expiry.Unix()),
		Path:     "/",
		Expires:  expiry,
		MaxAge:   int(sessionLifetime / time.Second),
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// authLogoutAll revokes every session cookie, including the caller's, by
// bumping the session epoch. The access token itself stays valid: rotate
// JAMMY_ACCESS_TOKEN to revoke that.
func (s *Server) authLogoutAll(w http.ResponseWriter, r *http.Request) {
	s.authOnce.Do(s.initAuth)
	s.epochMu.Lock()
	next := s.sessionEpoch.Load() + 1
	if s.Store != nil {
		if err := s.Store.SetSetting(r.Context(), sessionEpochSetting, []byte(strconv.FormatInt(next, 10)), false); err != nil {
			s.epochMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke sessions"})
			return
		}
	}
	s.sessionEpoch.Store(next)
	s.epochMu.Unlock()
	s.authLogout(w, r)
}

func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

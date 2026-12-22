package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/aaronburt/j3/internal/store"
)

// The owner's account: a username and password, optionally with TOTP codes
// and passkeys, plus named API keys and the signed-in devices. There is one
// owner. Until the account exists, JAMMY_ACCESS_TOKEN signs in; creating it
// turns that token into the first API key. `jammy-core reset-login` removes
// the account if the owner is locked out.

const (
	accountSetting = "auth_account"

	passwordMinRunes = 12
	passwordMaxBytes = 256
	nameMaxRunes     = 64
	maxAPIKeys       = 50
	maxKeyDays       = 3650

	// passwordMaxFailures caps wrong passwords and codes from all addresses
	// together per window, on top of the per-address limit: they are far easier
	// to guess than an API key.
	passwordMaxFailures = 50
	passwordFailureKey  = "password"

	// OWASP's minimum argon2id parameters.
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

type accountData struct {
	Username string `json:"username"`
	Salt     []byte `json:"salt"`
	Hash     []byte `json:"hash"`
	// UserHandle identifies the account to passkeys.
	UserHandle []byte `json:"user_handle"`
	// TOTP is the authenticator secret; codes are asked for when it is set.
	// PendingTOTP is one being set up and not yet confirmed.
	TOTP        string    `json:"totp,omitempty"`
	TOTPStep    int64     `json:"totp_step,omitempty"`
	PendingTOTP string    `json:"pending_totp,omitempty"`
	Recovery    [][]byte  `json:"recovery,omitempty"`
	Passkeys    []passkey `json:"passkeys,omitempty"`
}

func hashPassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
}

func (a *accountData) setPassword(password string) {
	a.Salt = make([]byte, 16)
	rand.Read(a.Salt)
	a.Hash = hashPassword(password, a.Salt)
}

func (a *accountData) passwordMatches(password string) bool {
	return len(password) <= passwordMaxBytes && subtle.ConstantTimeCompare(hashPassword(password, a.Salt), a.Hash) == 1
}

// useCode spends a TOTP or recovery code. The account must be saved after a
// true result, so that the code cannot be used again.
func (a *accountData) useCode(code string, now time.Time) bool {
	if step, ok := verifyTOTP(a.TOTP, code, now, a.TOTPStep); ok {
		a.TOTPStep = step
		return true
	}
	hash := hashKey(normalizeRecoveryCode(code))
	for i, h := range a.Recovery {
		if subtle.ConstantTimeCompare(h, hash) == 1 {
			a.Recovery = slices.Delete(a.Recovery, i, i+1)
			return true
		}
	}
	return false
}

// loadAccount returns nil when no account exists.
func (s *Server) loadAccount(ctx context.Context) (*accountData, error) {
	if s.Store == nil {
		return nil, nil
	}
	sealed, _, err := s.Store.GetSetting(ctx, accountSetting)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// An empty value is a reset account.
	if len(sealed) == 0 {
		return nil, nil
	}
	if s.Cipher == nil {
		return nil, errors.New("settings encryption not configured")
	}
	raw, err := s.Cipher.Open(sealed)
	if err != nil {
		return nil, err
	}
	var a accountData
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Server) accountExists(ctx context.Context) (bool, error) {
	if s.Store == nil {
		return false, nil
	}
	sealed, _, err := s.Store.GetSetting(ctx, accountSetting)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return len(sealed) > 0, err
}

// saveAccount is called with accountMu held.
func (s *Server) saveAccount(ctx context.Context, a *accountData) error {
	if s.Store == nil || s.Cipher == nil {
		return errors.New("settings encryption not configured")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	sealed, err := s.Cipher.Seal(raw)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, accountSetting, sealed, true)
}

// ResetLogin removes the account, its API keys and every session, so that
// JAMMY_ACCESS_TOKEN signs in again. A running server must be restarted
// afterwards to forget sessions that predate the device list.
func ResetLogin(ctx context.Context, st *store.Store) error {
	s := &Server{Store: st}
	if err := st.SetSetting(ctx, accountSetting, []byte{}, false); err != nil {
		return err
	}
	if err := st.DeleteAllAPIKeys(ctx); err != nil {
		return err
	}
	return s.revokeSessions(ctx, "")
}

// guessBlocked reports whether this client, or password guessing as a whole,
// is locked out.
func (s *Server) guessBlocked(key string) (bool, time.Duration) {
	if blocked, wait := s.limiter().blocked(key); blocked {
		return true, wait
	}
	return s.passwordFailures.blocked(passwordFailureKey)
}

func (s *Server) recordGuess(key string) {
	s.limiter().fail(key)
	s.passwordFailures.fail(passwordFailureKey)
}

func writeLockedOut(w http.ResponseWriter, wait time.Duration) {
	setRetryAfter(w, wait)
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts, try again later"})
}

func (s *Server) passwordSignIn(w http.ResponseWriter, r *http.Request, req signInRequest) {
	message, codeRequired := s.tryPasswordSignIn(w, r, req)
	if message == "" {
		return
	}
	// The delay is outside accountMu so that one guesser cannot queue the owner.
	delayFailure(r)
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": message, "code_required": codeRequired})
}

// tryPasswordSignIn writes the response itself unless it returns why the
// sign-in was refused. Everything runs under accountMu, so parallel requests
// cannot outrun the failure limits or reuse a code.
func (s *Server) tryPasswordSignIn(w http.ResponseWriter, r *http.Request, req signInRequest) (message string, codeRequired bool) {
	s.authOnce.Do(s.initAuth)
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	key := clientKey(r)
	if blocked, wait := s.guessBlocked(key); blocked {
		writeLockedOut(w, wait)
		return "", false
	}
	a, err := s.loadAccount(r.Context())
	if err != nil {
		log.Printf("auth: loading account: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
		return "", false
	}
	// Hash even when the username is wrong, so timing does not tell which was.
	passwordOK := a != nil && a.passwordMatches(req.Password)
	if a == nil || !passwordOK || !strings.EqualFold(strings.TrimSpace(req.Username), a.Username) {
		s.recordGuess(key)
		return "wrong username or password", false
	}
	method := "password"
	if a.TOTP != "" {
		if strings.TrimSpace(req.Code) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "enter the code from your authenticator app", "code_required": true})
			return "", false
		}
		if !a.useCode(req.Code, time.Now()) {
			s.recordGuess(key)
			return "wrong code", true
		}
		if err := s.saveAccount(r.Context(), a); err != nil {
			log.Printf("auth: saving account: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
			return "", false
		}
		method = "password and code"
	}
	s.limiter().succeed(key)
	s.finishSignIn(w, r, method)
	return "", false
}

// authMethods tells the sign-in screen which forms to offer.
func (s *Server) authMethods(w http.ResponseWriter, r *http.Request) {
	s.accountMu.Lock()
	a, err := s.loadAccount(r.Context())
	s.accountMu.Unlock()
	if err != nil {
		log.Printf("auth: loading account: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load sign-in options"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"account": a != nil, "passkey": a != nil && len(a.Passkeys) > 0})
}

type passkeyJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

type apiKeyJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	Hint       string `json:"hint"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
	ExpiresAt  int64  `json:"expires_at"`
	// Key is set only in the answer that creates or rotates it.
	Key string `json:"key,omitempty"`
}

type deviceJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Method     string `json:"method"`
	CreatedAt  int64  `json:"created_at"`
	LastSeenAt int64  `json:"last_seen_at"`
	Current    bool   `json:"current"`
}

type accountJSON struct {
	Account       bool          `json:"account"`
	Username      string        `json:"username"`
	TOTP          bool          `json:"totp"`
	RecoveryCodes int           `json:"recovery_codes_left"`
	Passkeys      []passkeyJSON `json:"passkeys"`
	Keys          []apiKeyJSON  `json:"keys"`
	Devices       []deviceJSON  `json:"devices"`
}

func keyJSON(k store.APIKey) apiKeyJSON {
	return apiKeyJSON{ID: k.ID, Name: k.Name, Scope: k.Scope, Hint: k.Hint, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, ExpiresAt: k.ExpiresAt}
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	s.accountMu.Lock()
	a, err := s.loadAccount(r.Context())
	s.accountMu.Unlock()
	if err != nil {
		writeInternal(w, "could not load the account", err)
		return
	}
	out := accountJSON{Passkeys: []passkeyJSON{}, Keys: []apiKeyJSON{}, Devices: []deviceJSON{}}
	if a != nil {
		out.Account, out.Username, out.TOTP, out.RecoveryCodes = true, a.Username, a.TOTP != "", len(a.Recovery)
		for _, p := range a.Passkeys {
			out.Passkeys = append(out.Passkeys, passkeyJSON{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt})
		}
	}
	keys, err := s.Store.ListAPIKeys(r.Context())
	if err != nil {
		writeInternal(w, "could not list the API keys", err)
		return
	}
	for _, k := range keys {
		out.Keys = append(out.Keys, keyJSON(k))
	}
	devices, err := s.Store.ListDevices(r.Context(), time.Now().Unix())
	if err != nil {
		writeInternal(w, "could not list the devices", err)
		return
	}
	current := principalFrom(r.Context()).device
	for _, d := range devices {
		out.Devices = append(out.Devices, deviceJSON{ID: d.ID, Name: d.Name, Method: d.Method, CreatedAt: d.CreatedAt, LastSeenAt: d.LastSeenAt, Current: d.ID == current})
	}
	writeJSON(w, http.StatusOK, out)
}

func writeInternal(w http.ResponseWriter, message string, err error) {
	log.Printf("auth: %s: %v", message, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": message})
}

// accountRequest is the body of every account change. Current proves the
// caller is the owner: a session alone cannot change how they sign in.
type accountRequest struct {
	Current     string `json:"current"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	ExpiresDays int    `json:"expires_days"`
}

func readAccountRequest(w http.ResponseWriter, r *http.Request) (accountRequest, bool) {
	var req accountRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return req, false
	}
	return req, true
}

// confirm checks proof and writes the error if it is wrong. The answer is 403,
// not 401: the session itself is still good.
func (s *Server) confirm(w http.ResponseWriter, r *http.Request, matches func() bool, wrong string) bool {
	s.authOnce.Do(s.initAuth)
	key := clientKey(r)
	if blocked, wait := s.guessBlocked(key); blocked {
		writeLockedOut(w, wait)
		return false
	}
	if matches() {
		return true
	}
	s.recordGuess(key)
	writeJSON(w, http.StatusForbidden, map[string]string{"error": wrong})
	return false
}

// changeAccount runs change on the account once the current password is
// confirmed, saves it, and then answers with what change returned.
func (s *Server) changeAccount(w http.ResponseWriter, r *http.Request, current string, change func(a *accountData) (any, error)) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	a, err := s.loadAccount(r.Context())
	if err != nil {
		writeInternal(w, "could not load the account", err)
		return
	}
	if a == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "create a username and password first"})
		return
	}
	if !s.confirm(w, r, func() bool { return a.passwordMatches(current) }, "wrong password") {
		return
	}
	out, err := change(a)
	var bad badRequest
	switch {
	case errors.As(err, &bad):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": bad.Error()})
		return
	case err != nil:
		writeInternal(w, "could not change the account", err)
		return
	}
	if err := s.saveAccount(r.Context(), a); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	if out == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type badRequest string

func (b badRequest) Error() string { return string(b) }

func validName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n > 0 && n <= nameMaxRunes && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// cleanName keeps the printable start of an untrusted label.
func cleanName(name string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(name) {
		if n == limit {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

func checkCredentials(username, password string) error {
	switch {
	case !validName(username):
		return badRequest("username must be 1 to 64 characters")
	case utf8.RuneCountInString(password) < passwordMinRunes:
		return badRequest("password must be at least 12 characters")
	case len(password) > passwordMaxBytes:
		return badRequest("password is too long")
	}
	return nil
}

// putAccount creates the account, or changes its username and password.
func (s *Server) putAccount(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if err := checkCredentials(req.Username, req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.accountMu.Lock()
	exists, err := s.accountExists(r.Context())
	if err != nil {
		s.accountMu.Unlock()
		writeInternal(w, "could not load the account", err)
		return
	}
	if !exists {
		defer s.accountMu.Unlock()
		s.createAccount(w, r, req)
		return
	}
	s.accountMu.Unlock()
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		a.Username = req.Username
		a.setPassword(req.Password)
		// A new password signs out every other session.
		device := principalFrom(r.Context()).device
		if err := s.revokeSessions(r.Context(), device); err != nil {
			return nil, err
		}
		s.setSessionCookie(w, r, device)
		return nil, nil
	})
}

// createAccount is called with accountMu held.
func (s *Server) createAccount(w http.ResponseWriter, r *http.Request, req accountRequest) {
	if !s.confirm(w, r, func() bool { return s.validToken(req.Current) }, "wrong access key") {
		return
	}
	a := &accountData{Username: req.Username, UserHandle: make([]byte, 64)}
	rand.Read(a.UserHandle)
	a.setPassword(req.Password)
	// The access token carries on as an API key, so scripts keep working.
	if err := s.Store.DeleteAllAPIKeys(r.Context()); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	if err := s.Store.AddAPIKey(r.Context(), store.APIKey{
		ID: newID(), Name: "Access key", Scope: scopeFull,
		Hash: hashKey(s.AccessToken), Hint: keyHint(s.AccessToken), CreatedAt: time.Now().Unix(),
	}); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	if err := s.saveAccount(r.Context(), a); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) startTOTP(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		if a.TOTP != "" {
			return nil, badRequest("codes are already on")
		}
		a.PendingTOTP = newTOTPSecret()
		return map[string]string{"secret": a.PendingTOTP, "uri": totpURI(a.PendingTOTP, a.Username)}, nil
	})
}

// confirmTOTP turns codes on once the owner shows their app produces them. The
// password was checked when setup started.
func (s *Server) confirmTOTP(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	a, err := s.loadAccount(r.Context())
	if err != nil {
		writeInternal(w, "could not load the account", err)
		return
	}
	if a == nil || a.PendingTOTP == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "start setting up codes first"})
		return
	}
	step, ok := verifyTOTP(a.PendingTOTP, req.Code, time.Now(), 0)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that code is not right; check the time on your phone"})
		return
	}
	codes, hashes := newRecoveryCodes()
	a.TOTP, a.PendingTOTP, a.TOTPStep, a.Recovery = a.PendingTOTP, "", step, hashes
	if err := s.saveAccount(r.Context(), a); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
}

func (s *Server) deleteTOTP(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		a.TOTP, a.PendingTOTP, a.TOTPStep, a.Recovery = "", "", 0, nil
		return nil, nil
	})
}

func (s *Server) newRecovery(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		if a.TOTP == "" {
			return nil, badRequest("turn codes on first")
		}
		codes, hashes := newRecoveryCodes()
		a.Recovery = hashes
		return map[string][]string{"recovery_codes": codes}, nil
	})
}

func newAPIKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return "jmy_" + base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.changeAccount(w, r, req.Current, func(*accountData) (any, error) {
		name := strings.TrimSpace(req.Name)
		switch {
		case !validName(name):
			return nil, badRequest("name must be 1 to 64 characters")
		case req.Scope != scopeFull && req.Scope != scopeChat && req.Scope != scopeRead:
			return nil, badRequest("scope must be full, chat or read")
		case req.ExpiresDays < 0 || req.ExpiresDays > maxKeyDays:
			return nil, badRequest("expiry must be 0 (never) to 3650 days")
		}
		keys, err := s.Store.ListAPIKeys(r.Context())
		if err != nil {
			return nil, err
		}
		if len(keys) >= maxAPIKeys {
			return nil, badRequest("too many API keys; revoke one first")
		}
		now := time.Now()
		secret := newAPIKey()
		k := store.APIKey{ID: newID(), Name: name, Scope: req.Scope, Hash: hashKey(secret), Hint: keyHint(secret), CreatedAt: now.Unix()}
		if req.ExpiresDays > 0 {
			k.ExpiresAt = now.AddDate(0, 0, req.ExpiresDays).Unix()
		}
		if err := s.Store.AddAPIKey(r.Context(), k); err != nil {
			return nil, err
		}
		out := keyJSON(k)
		out.Key = secret
		return out, nil
	})
}

// rotateKey replaces a key's secret. A key with an expiry gets the same
// lifetime again, starting now.
func (s *Server) rotateKey(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	s.changeAccount(w, r, req.Current, func(*accountData) (any, error) {
		k, err := s.Store.GetAPIKey(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			return nil, badRequest("no such API key")
		}
		if err != nil {
			return nil, err
		}
		now := time.Now().Unix()
		if k.ExpiresAt != 0 {
			k.ExpiresAt = now + (k.ExpiresAt - k.CreatedAt)
		}
		secret := newAPIKey()
		k.Hash, k.Hint, k.CreatedAt, k.LastUsedAt = hashKey(secret), keyHint(secret), now, 0
		if err := s.Store.RotateAPIKey(r.Context(), k); err != nil {
			return nil, err
		}
		out := keyJSON(k)
		out.Key = secret
		return out, nil
	})
}

// Revoking a key or signing a device out only removes access, so neither asks
// for the password.
func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	writeDeleted(w, s.Store.DeleteAPIKey(r.Context(), r.PathValue("id")), "no such API key")
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.Store.DeleteDevice(r.Context(), id)
	if err == nil && id == principalFrom(r.Context()).device {
		clearSessionCookie(w, r)
	}
	writeDeleted(w, err, "no such device")
}

func writeDeleted(w http.ResponseWriter, err error, missing string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": missing})
	case err != nil:
		writeInternal(w, "could not remove it", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

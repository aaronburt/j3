package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys (WebAuthn). The browser binds a passkey to the domain it was made
// on and only offers it to that domain, over HTTPS (or on localhost). They are
// verified with user verification required, so a passkey is two factors on its
// own and needs neither the password nor a TOTP code.

const (
	ceremonyLifetime = 5 * time.Minute
	maxCeremonies    = 256
	maxPasskeys      = 20
)

type passkey struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	CreatedAt  int64               `json:"created_at"`
	LastUsedAt int64               `json:"last_used_at"`
	Credential webauthn.Credential `json:"credential"`
}

// ceremony is a registration or sign-in in progress.
type ceremony struct {
	data     webauthn.SessionData
	register bool
	device   string
	expires  time.Time
}

func (s *Server) keepCeremony(c ceremony) string {
	s.ceremonyMu.Lock()
	defer s.ceremonyMu.Unlock()
	now := time.Now()
	if s.ceremonies == nil {
		s.ceremonies = map[string]ceremony{}
	}
	oldest := ""
	for id, other := range s.ceremonies {
		if now.After(other.expires) {
			delete(s.ceremonies, id)
		} else if oldest == "" || other.expires.Before(s.ceremonies[oldest].expires) {
			oldest = id
		}
	}
	if len(s.ceremonies) >= maxCeremonies {
		delete(s.ceremonies, oldest)
	}
	id := newID()
	c.expires = now.Add(ceremonyLifetime)
	s.ceremonies[id] = c
	return id
}

// takeCeremony returns a ceremony once.
func (s *Server) takeCeremony(id string) (ceremony, bool) {
	s.ceremonyMu.Lock()
	defer s.ceremonyMu.Unlock()
	c, ok := s.ceremonies[id]
	delete(s.ceremonies, id)
	return c, ok && time.Now().Before(c.expires)
}

// relyingParty identifies this server by the page the browser is on, which
// must be this server's own address or one in JAMMY_ALLOWED_ORIGINS.
func (s *Server) relyingParty(r *http.Request) (*webauthn.WebAuthn, error) {
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || !s.ownOrigin(u, r.Host) {
		return nil, errors.New("passkeys only work from Jammy's own address; add it to JAMMY_ALLOWED_ORIGINS")
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil || (u.Scheme != "https" && host != "localhost") {
		return nil, errors.New("passkeys need Jammy to be opened on a domain name over HTTPS, or on localhost")
	}
	return webauthn.New(&webauthn.Config{RPID: host, RPDisplayName: "Jammy", RPOrigins: []string{origin}})
}

func (s *Server) ownOrigin(u *url.URL, host string) bool {
	return strings.EqualFold(u.Host, host) || s.listedOrigin(u)
}

// listedOrigin reports whether u matches JAMMY_ALLOWED_ORIGINS, using the same
// pattern matching as the WebSocket origin check.
func (s *Server) listedOrigin(u *url.URL) bool {
	for _, pattern := range s.Origins {
		target := u.Host
		if strings.Contains(pattern, "://") {
			target = u.Scheme + "://" + u.Host
		}
		if ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(target)); err == nil && ok {
			return true
		}
	}
	return false
}

type webauthnUser struct{ a *accountData }

func (u webauthnUser) WebAuthnID() []byte          { return u.a.UserHandle }
func (u webauthnUser) WebAuthnName() string        { return u.a.Username }
func (u webauthnUser) WebAuthnDisplayName() string { return u.a.Username }
func (u webauthnUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(u.a.Passkeys))
	for i, p := range u.a.Passkeys {
		out[i] = p.Credential
	}
	return out
}

type ceremonyRequest struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
}

func readCeremony(w http.ResponseWriter, r *http.Request) (ceremonyRequest, bool) {
	var req ceremonyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return req, false
	}
	return req, true
}

func (s *Server) passkeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		if len(a.Passkeys) >= maxPasskeys {
			return nil, badRequest("too many passkeys; remove one first")
		}
		user := webauthnUser{a}
		creation, data, err := rp.BeginRegistration(user,
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
			webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
				ResidentKey:        protocol.ResidentKeyRequirementRequired,
				RequireResidentKey: protocol.ResidentKeyRequired(),
				UserVerification:   protocol.VerificationRequired,
			}),
			webauthn.WithExclusions(webauthn.Credentials(user.WebAuthnCredentials()).CredentialDescriptors()))
		if err != nil {
			return nil, err
		}
		id := s.keepCeremony(ceremony{data: *data, register: true, device: principalFrom(r.Context()).device})
		return map[string]any{"id": id, "publicKey": creation.Response}, nil
	})
}

// passkeyRegister saves the new passkey. The password was checked when the
// options were made, and only the device that asked for them can finish.
func (s *Server) passkeyRegister(w http.ResponseWriter, r *http.Request) {
	req, ok := readCeremony(w, r)
	if !ok {
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	c, ok := s.takeCeremony(req.ID)
	if !ok || !c.register || c.device != principalFrom(r.Context()).device {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that took too long, try again"})
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(req.Credential)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the browser sent an unreadable passkey"})
		return
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	a, err := s.loadAccount(r.Context())
	if err != nil || a == nil {
		writeInternal(w, "could not load the account", err)
		return
	}
	credential, err := rp.CreateCredential(webauthnUser{a}, c.data, parsed)
	if err != nil {
		log.Printf("auth: registering passkey: %v", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the passkey could not be verified"})
		return
	}
	name := cleanName(req.Name, nameMaxRunes)
	if name == "" {
		name = "Passkey on " + deviceName(r.UserAgent())
	}
	a.Passkeys = append(a.Passkeys, passkey{
		ID: base64.RawURLEncoding.EncodeToString(credential.ID), Name: name,
		CreatedAt: time.Now().Unix(), Credential: *credential,
	})
	if err := s.saveAccount(r.Context(), a); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	req, ok := readAccountRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	s.changeAccount(w, r, req.Current, func(a *accountData) (any, error) {
		n := len(a.Passkeys)
		a.Passkeys = slices.DeleteFunc(a.Passkeys, func(p passkey) bool { return p.ID == id })
		if len(a.Passkeys) == n {
			return nil, badRequest("no such passkey")
		}
		return nil, nil
	})
}

func (s *Server) passkeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	rp, err := s.relyingParty(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	assertion, data, err := rp.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		writeInternal(w, "could not start passkey sign-in", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": s.keepCeremony(ceremony{data: *data}), "publicKey": assertion.Response})
}

func (s *Server) passkeyLogin(w http.ResponseWriter, r *http.Request) {
	req, ok := readCeremony(w, r)
	if !ok {
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	refuse := func(why any) {
		log.Printf("auth: passkey sign-in refused: %v", why)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that passkey was not accepted"})
	}
	c, ok := s.takeCeremony(req.ID)
	if !ok || c.register {
		refuse("unknown or expired attempt")
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(req.Credential)
	if err != nil {
		refuse(err)
		return
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	a, err := s.loadAccount(r.Context())
	if err != nil {
		writeInternal(w, "could not load the account", err)
		return
	}
	if a == nil {
		refuse("no account")
		return
	}
	_, credential, err := rp.ValidatePasskeyLogin(func(_, userHandle []byte) (webauthn.User, error) {
		if !bytes.Equal(userHandle, a.UserHandle) {
			return nil, errors.New("unknown user")
		}
		return webauthnUser{a}, nil
	}, c.data, parsed)
	if err != nil {
		refuse(err)
		return
	}
	if credential.Authenticator.CloneWarning {
		refuse("the authenticator's counter went backwards")
		return
	}
	for i := range a.Passkeys {
		if bytes.Equal(a.Passkeys[i].Credential.ID, credential.ID) {
			a.Passkeys[i].Credential = *credential
			a.Passkeys[i].LastUsedAt = time.Now().Unix()
		}
	}
	if err := s.saveAccount(r.Context(), a); err != nil {
		writeInternal(w, "could not save the account", err)
		return
	}
	s.finishSignIn(w, r, "passkey")
}

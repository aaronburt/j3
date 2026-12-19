package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/sshx"
)

const maxSSHHosts = 32

var sshHostNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// sshHostJSON is what the UI sees. The private key is write-only: it is never
// sent back, only whether one is stored.
type sshHostJSON struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Host        string `json:"host"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user"`
	PrivateKey  string `json:"private_key,omitempty"`
	HasKey      bool   `json:"has_key"`
	HostKey     string `json:"host_key"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Approval    string `json:"approval,omitempty"`
}

func sshHostsView(hosts []config.SSHHost) []sshHostJSON {
	out := make([]sshHostJSON, len(hosts))
	for i, h := range hosts {
		out[i] = sshHostJSON{Name: h.Name, Description: h.Description, Host: h.Host, Port: h.Port, User: h.User, HasKey: h.PrivateKey != "", HostKey: h.HostKey, Fingerprint: sshx.Fingerprint(h.HostKey), Approval: h.Approval}
	}
	return out
}

func (s *Server) listSSHHosts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"hosts": sshHostsView(s.Config.Load().SSHHosts)})
}

func (s *Server) putSSHHosts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hosts []sshHostJSON `json:"hosts"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(req.Hosts) > maxSSHHosts {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many ssh hosts"})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old := s.Config.Load()
	hosts := make([]config.SSHHost, 0, len(req.Hosts))
	seen := map[string]bool{}
	for _, in := range req.Hosts {
		h := config.SSHHost{Name: in.Name, Description: in.Description, Host: in.Host, Port: in.Port, User: in.User, PrivateKey: in.PrivateKey, HostKey: in.HostKey, Approval: in.Approval}
		if !sshHostNameRE.MatchString(h.Name) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host name %q must be lowercase letters, digits, - or _", h.Name)})
			return
		}
		if seen[h.Name] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("duplicate host %q", h.Name)})
			return
		}
		seen[h.Name] = true
		if h.PrivateKey == "" {
			prev, ok := old.SSHHost(h.Name)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %q needs a private key", h.Name)})
				return
			}
			h.PrivateKey = prev.PrivateKey
		}
		switch h.Approval {
		case "", "ask", "auto":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %q: approval must be empty, ask or auto", h.Name)})
			return
		}
		if len(h.Description) > 200 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "description is too long"})
			return
		}
		if err := sshx.Validate(sshx.Target{Name: h.Name, Host: h.Host, Port: h.Port, User: h.User, PrivateKey: h.PrivateKey, HostKey: h.HostKey}); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %q: %v", h.Name, err)})
			return
		}
		hosts = append(hosts, h)
	}
	next := cloneRuntime(old)
	next.SSHHosts = hosts
	if s.Cipher != nil && s.Store != nil {
		if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	s.Config.Store(next)
	writeJSON(w, http.StatusOK, map[string]any{"hosts": sshHostsView(next.SSHHosts)})
}

// scanSSHHost fetches a server's host key so the user can confirm its
// fingerprint before trusting it. It authenticates nothing.
func (s *Server) scanSSHHost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil || req.Host == "" || req.Port < 0 || req.Port > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "host and a valid port are required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	key, fp, err := sshx.ScanHostKey(ctx, req.Host, req.Port)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"host_key": key, "fingerprint": fp})
}

package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"github.com/aaronburt/j3/internal/config"
)

const (
	maxSecrets          = 64
	maxSecretHosts      = 16
	maxSecretValueBytes = 8 << 10
	minSecretValueBytes = 8
)

type secretJSON struct {
	Name  string   `json:"name"`
	Hint  string   `json:"hint"`
	Hosts []string `json:"hosts"`
}

func secretsFrom(rc *config.RuntimeConfig) []secretJSON {
	out := make([]secretJSON, 0, len(rc.Secrets))
	for name, sec := range rc.Secrets {
		out = append(out, secretJSON{Name: name, Hint: keyHint(sec.Value), Hosts: append([]string{}, sec.Hosts...)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// listSecrets returns names, a masked hint and the allowed hosts. Values are
// write-only: no endpoint ever returns one.
func (s *Server) listSecrets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secretsFrom(s.Config.Load())})
}

// putSecret creates or updates a secret. "value" may be omitted on update to
// keep the stored value and change only the hosts.
func (s *Server) putSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !config.ValidSecretName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must start with a letter and use only letters, digits and underscores (max 64)"})
		return
	}
	var req struct {
		Value *string  `json:"value"`
		Hosts []string `json:"hosts"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<15)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if len(req.Hosts) == 0 || len(req.Hosts) > maxSecretHosts {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "list between 1 and 16 allowed hosts"})
		return
	}
	hosts := make([]string, 0, len(req.Hosts))
	seen := map[string]bool{}
	for _, raw := range req.Hosts {
		h, ok := config.NormalizeSecretHost(raw)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid host " + raw + ": use api.example.com or *.example.com"})
			return
		}
		if !seen[h] {
			seen[h] = true
			hosts = append(hosts, h)
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	next := cloneRuntime(s.Config.Load())
	cur, exists := next.Secrets[name]
	value := cur.Value
	if req.Value != nil {
		value = strings.TrimSpace(*req.Value)
		if len(value) < minSecretValueBytes || len(value) > maxSecretValueBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "value must be between 8 and 8192 bytes"})
			return
		}
		for _, r := range value {
			if unicode.IsControl(r) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "value must not contain control characters or newlines"})
				return
			}
		}
	} else if !exists {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "value is required for a new secret"})
		return
	}
	if !exists && len(next.Secrets) >= maxSecrets {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many secrets"})
		return
	}
	if next.Secrets == nil {
		next.Secrets = map[string]config.Secret{}
	}
	next.Secrets[name] = config.Secret{Value: value, Hosts: hosts}
	if !s.saveRuntime(w, r, next) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secretsFrom(next)})
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	next := cloneRuntime(s.Config.Load())
	if _, ok := next.Secrets[name]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such secret"})
		return
	}
	delete(next.Secrets, name)
	if len(next.Secrets) == 0 {
		next.Secrets = nil
	}
	if !s.saveRuntime(w, r, next) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secretsFrom(next)})
}

// saveRuntime persists next and swaps it in. Callers hold settingsMu.
func (s *Server) saveRuntime(w http.ResponseWriter, r *http.Request, next *config.RuntimeConfig) bool {
	if s.Cipher != nil && s.Store != nil {
		if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return false
		}
	}
	s.Config.Store(next)
	return true
}

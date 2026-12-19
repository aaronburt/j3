package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/aaronburt/j3/internal/config"
)

const maxSSHApprovals = 64

type sshHostJSON struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Approval    string `json:"approval,omitempty"`
}

// listSSHHosts reports the logins the jammy-ssh container offers plus the
// per-host approval each one has here. Keys and host keys live only in that
// container and never reach core or the UI.
func (s *Server) listSSHHosts(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"enabled": false, "hosts": []sshHostJSON{}}
	if s.Agent == nil || s.Agent.SSH == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["enabled"] = true
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	logins, err := s.Agent.SSH.Logins(ctx)
	if err != nil {
		out["error"] = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	approvals := s.Config.Load().SSHApprovals
	hosts := make([]sshHostJSON, 0, len(logins))
	for _, l := range logins {
		hosts = append(hosts, sshHostJSON{Name: l.Name, Description: l.Description, Approval: approvals[l.Name]})
	}
	out["hosts"] = hosts
	writeJSON(w, http.StatusOK, out)
}

// putSSHApprovals replaces the per-host approval settings. Values are "ask",
// "auto", or "" (follow the ssh_exec tool policy, the classifier by default).
func (s *Server) putSSHApprovals(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Approvals map[string]string `json:"approvals"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.Approvals == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "approvals is required"})
		return
	}
	if len(req.Approvals) > maxSSHApprovals {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many entries"})
		return
	}
	clean := make(map[string]string, len(req.Approvals))
	for name, v := range req.Approvals {
		if name == "" || len(name) > 256 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid host name"})
			return
		}
		switch v {
		case "":
		case "ask", "auto":
			clean[name] = v
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %q: approval must be empty, ask or auto", name)})
			return
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	next := cloneRuntime(s.Config.Load())
	next.SSHApprovals = clean
	if len(clean) == 0 {
		next.SSHApprovals = nil
	}
	if s.Cipher != nil && s.Store != nil {
		if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	s.Config.Store(next)
	writeJSON(w, http.StatusOK, map[string]any{"approvals": clean})
}

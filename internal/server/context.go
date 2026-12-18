package server

import (
	"net/http"
	"strings"
)

type contextInfoJSON struct {
	ContextLimit int `json:"context_limit"`
	CompactLimit int `json:"compact_limit"`
}

func (s *Server) getContextInfo(w http.ResponseWriter, r *http.Request) {
	rc := s.Config.Load()
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if provider == "" && rc != nil {
		provider = rc.DefaultProvider
	}
	if model == "" && rc != nil {
		model = rc.DefaultModel
	}
	if provider == "" || model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider and model are required"})
		return
	}
	if rc == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown provider"})
		return
	}
	if _, ok := rc.Providers[provider]; !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown provider"})
		return
	}
	if s.Agent == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agent not configured"})
		return
	}
	limit, compact := s.Agent.ContextInfo(r.Context(), provider, model)
	writeJSON(w, http.StatusOK, contextInfoJSON{ContextLimit: limit, CompactLimit: compact})
}

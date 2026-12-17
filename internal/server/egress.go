package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var domainPattern = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

func validDomain(domain string) bool {
	if len(domain) > 253 || !domainPattern.MatchString(domain) {
		return false
	}
	for _, label := range strings.Split(strings.TrimPrefix(domain, "*."), ".") {
		if len(label) > 63 {
			return false
		}
	}
	return true
}

type allowEntryJSON struct {
	Domain  string `json:"domain"`
	AddedBy string `json:"added_by"`
}

type auditEntryJSON struct {
	ID        int64     `json:"id"`
	Source    string    `json:"source"`
	Method    string    `json:"method"`
	Domain    string    `json:"domain"`
	Allowed   bool      `json:"allowed"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) listEgressAllowlist(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Store.AllowEntries(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]allowEntryJSON, len(entries))
	for i, e := range entries {
		out[i] = allowEntryJSON{Domain: e.Domain, AddedBy: e.AddedBy}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addEgressAllowlist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if !validDomain(domain) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid domain"})
		return
	}
	if err := s.Store.AddDomain(r.Context(), domain, "you"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if s.Allow != nil {
		s.Allow.Add(domain)
	}
	writeJSON(w, http.StatusCreated, allowEntryJSON{Domain: domain, AddedBy: "you"})
}

func (s *Server) deleteEgressAllowlist(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(strings.TrimSpace(r.PathValue("domain")))
	if err := s.Store.RemoveDomain(r.Context(), domain); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if s.Allow != nil {
		s.Allow.Remove(domain)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) egressAudit(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		limit = n
	}
	if limit > 500 {
		limit = 500
	}
	entries, err := s.Store.RecentEgress(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]auditEntryJSON, len(entries))
	for i, e := range entries {
		out[i] = auditEntryJSON{ID: e.ID, Source: e.Source, Method: e.Method, Domain: e.Domain, Allowed: e.Allowed, CreatedAt: e.CreatedAt}
	}
	writeJSON(w, http.StatusOK, out)
}

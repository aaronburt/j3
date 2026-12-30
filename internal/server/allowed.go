package server

import (
	"net/http"

	"github.com/aaronburt/j3/internal/store"
)

func (s *Server) listAllowedScripts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.AllowedScripts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, append([]store.AllowedScript{}, list...))
}

func (s *Server) deleteAllowedScript(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RemoveAllowedScript(r.Context(), r.PathValue("hash")); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

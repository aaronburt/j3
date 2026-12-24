package server

import (
	"net/http"

	"github.com/aaronburt/j3/internal/store"
)

func (s *Server) listBotBlocks(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.BotBlocks(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, append([]store.BotBlock{}, list...))
}

func (s *Server) deleteBotBlock(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RemoveBotBlock(r.Context(), r.PathValue("host")); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

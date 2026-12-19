package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/aaronburt/j3/internal/llm"
)

type modelLister interface {
	ListProviderModels(ctx context.Context, provider string, refresh bool) ([]llm.ProviderModel, error)
}

type providerModelsJSON struct {
	Provider string              `json:"provider"`
	Models   []llm.ProviderModel `json:"models"`
}

func (s *Server) listProviderModels(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !validProviderName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid provider name"})
		return
	}
	rc := s.Config.Load()
	if rc == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "provider not found"})
		return
	}
	if _, ok := rc.Providers[name]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "provider not found"})
		return
	}
	if s.Agent == nil || s.Agent.LLM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "llm client is not available"})
		return
	}
	ml, ok := s.Agent.LLM.(modelLister)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "listing models is not supported by the active LLM client"})
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	models, err := ml.ListProviderModels(r.Context(), name, refresh)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if models == nil {
		models = []llm.ProviderModel{}
	}
	writeJSON(w, http.StatusOK, providerModelsJSON{
		Provider: name,
		Models:   models,
	})
}

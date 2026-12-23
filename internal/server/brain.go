package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"

	"github.com/aaronburt/j3/internal/agent"
)

const maxBrainBody = 64 << 10

type contentJSON struct {
	Content string `json:"content"`
}

type memoryJSON struct {
	Content string `json:"content"`
	Cap     int    `json:"cap"`
}

type skillJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type skillDetailJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

func (s *Server) getSoul(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	content, err := s.Brain.Soul()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, contentJSON{Content: content})
}

func (s *Server) putSoul(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	var req contentJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrainBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Brain.SetSoul(req.Content); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getHeartbeat(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	content, err := s.Brain.Heartbeat()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, contentJSON{Content: content})
}

func (s *Server) putHeartbeat(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	var req contentJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrainBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Brain.SetHeartbeat(req.Content); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getMemory(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	content, err := s.Brain.Memory()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, memoryJSON{Content: content, Cap: agent.MemoryCap})
}

func (s *Server) putMemory(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	var req contentJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrainBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Brain.SetMemory(req.Content); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	list, err := s.Brain.Skills()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]skillJSON, len(list))
	for i, k := range list {
		out[i] = skillJSON{Name: k.Name, Description: k.Description}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSkill(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	k, body, err := s.Brain.Skill(r.PathValue("name"))
	switch {
	case errors.Is(err, agent.ErrInvalidSkillName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, os.ErrNotExist):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "skill not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, skillDetailJSON{Name: k.Name, Description: k.Description, Body: body})
	}
}

func (s *Server) putSkill(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	var req struct {
		Description string `json:"description"`
		Body        string `json:"body"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrainBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	err := s.Brain.SaveSkill(r.PathValue("name"), req.Description, req.Body)
	switch {
	case errors.Is(err, agent.ErrInvalidSkillName), errors.Is(err, agent.ErrInvalidSkillDescription):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "brain not configured"})
		return
	}
	err := s.Brain.DeleteSkill(r.PathValue("name"))
	switch {
	case errors.Is(err, agent.ErrInvalidSkillName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, os.ErrNotExist):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "skill not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

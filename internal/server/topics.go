package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/aaronburt/j3/internal/agent"
)

type topicJSON struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Size        int     `json:"size"`
	Cap         int     `json:"cap"`
	Content     *string `json:"content,omitempty"`
}

func topicError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, agent.ErrTopicNotFound):
		status = http.StatusNotFound
	case errors.Is(err, agent.ErrInvalidTopicName), errors.Is(err, agent.ErrInvalidTopicDescription),
		errors.Is(err, agent.ErrTopicFull), errors.Is(err, agent.ErrTooManyTopics):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

var errNoBrain = errors.New("brain not configured")

func (s *Server) listTopics(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		topicError(w, errNoBrain)
		return
	}
	list, err := s.Brain.Topics()
	if err != nil {
		topicError(w, err)
		return
	}
	out := make([]topicJSON, len(list))
	for i, t := range list {
		out[i] = topicJSON{Name: t.Name, Description: t.Description, Size: t.Size, Cap: agent.TopicCap}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getTopic(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		topicError(w, errNoBrain)
		return
	}
	t, body, err := s.Brain.Topic(r.PathValue("name"))
	if err != nil {
		topicError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, topicJSON{Name: t.Name, Description: t.Description, Size: t.Size, Cap: agent.TopicCap, Content: &body})
}

func (s *Server) putTopic(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		topicError(w, errNoBrain)
		return
	}
	var req struct {
		Description string `json:"description"`
		Content     string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrainBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Brain.SaveTopic(r.PathValue("name"), req.Description, req.Content); err != nil {
		topicError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteTopic(w http.ResponseWriter, r *http.Request) {
	if s.Brain == nil {
		topicError(w, errNoBrain)
		return
	}
	if err := s.Brain.DeleteTopic(r.PathValue("name")); err != nil {
		topicError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

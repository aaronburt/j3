package server

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/aaronburt/j3/internal/agent"
)

type timeZoneJSON struct {
	// Zone is the one in use: Choice if set, else Detected.
	Zone     string `json:"zone"`
	Choice   string `json:"choice"`
	Detected string `json:"detected"`
}

// userZone is the user's time zone, or "" when it is not known.
func (s *Server) userZone(r *http.Request) string {
	zone, err := s.Store.UserTimeZone(r.Context())
	if err != nil {
		log.Printf("time zone: %v", err)
	}
	if !agent.ValidTimeZone(zone) {
		return ""
	}
	return zone
}

func (s *Server) writeTimeZone(w http.ResponseWriter, r *http.Request) {
	choice, detected, err := s.Store.TimeZones(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, timeZoneJSON{Zone: s.userZone(r), Choice: choice, Detected: detected})
}

func (s *Server) getTimeZone(w http.ResponseWriter, r *http.Request) {
	s.writeTimeZone(w, r)
}

// putTimeZone records the zone the browser is in (detected) or the user's own
// pick (choice, "" for automatic).
func (s *Server) putTimeZone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Choice   *string `json:"choice"`
		Detected *string `json:"detected"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if (req.Choice != nil && *req.Choice != "" && !agent.ValidTimeZone(*req.Choice)) ||
		(req.Detected != nil && !agent.ValidTimeZone(*req.Detected)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown time zone"})
		return
	}
	var err error
	if req.Choice != nil {
		err = s.Store.SetTimeZoneChoice(r.Context(), *req.Choice)
	}
	if req.Detected != nil && err == nil {
		err = s.Store.SetDetectedTimeZone(r.Context(), *req.Detected)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.writeTimeZone(w, r)
}

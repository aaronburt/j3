package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/store"
)

type CronControl interface {
	Reload(context.Context) error
	RunNow(string) error
}

type cronJSON struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Schedule      string     `json:"schedule"`
	Prompt        string     `json:"prompt"`
	Provider      string     `json:"provider"`
	Model         string     `json:"model"`
	MaxSteps      int        `json:"max_steps"`
	Enabled       bool       `json:"enabled"`
	LastRunAt     *time.Time `json:"last_run_at"`
	LastStatus    string     `json:"last_status"`
	LastSessionID string     `json:"last_session_id"`
	Once          bool       `json:"once"`
}

type cronRequest struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Prompt   string `json:"prompt"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	MaxSteps *int   `json:"max_steps"`
	Enabled  *bool  `json:"enabled"`
}

func toCronJSON(j store.CronJob) cronJSON {
	return cronJSON{
		ID:            j.ID,
		Name:          j.Name,
		Schedule:      j.Schedule,
		Prompt:        j.Prompt,
		Provider:      j.Provider,
		Model:         j.Model,
		MaxSteps:      j.MaxSteps,
		Enabled:       j.Enabled,
		LastRunAt:     j.LastRunAt,
		LastStatus:    j.LastStatus,
		LastSessionID: j.LastSessionID,
		Once:          j.RunOnce,
	}
}

func (s *Server) cronAvailable(w http.ResponseWriter) bool {
	if s.Cron == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "cron scheduler unavailable"})
		return false
	}
	return true
}

func (s *Server) listCrons(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	jobs, err := s.Store.ListCrons(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]cronJSON, len(jobs))
	for i, j := range jobs {
		out[i] = toCronJSON(j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	var req cronRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	job, msg := s.validateCron(req, 15)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	job.Schedule = agent.ZonedSchedule(job.Schedule, s.userZone(r))
	job.ID = newID()
	job.Enabled = true
	if req.Enabled != nil {
		job.Enabled = *req.Enabled
	}
	if err := s.saveCron(r.Context(), job); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, toCronJSON(job))
}

func (s *Server) updateCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	id := r.PathValue("id")
	existing, ok, err := s.findCron(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cron not found"})
		return
	}
	var req cronRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	job, msg := s.validateCron(req, existing.MaxSteps)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	existing.Name = job.Name
	// An unchanged schedule keeps the zone it was saved in.
	if job.Schedule != existing.Schedule {
		existing.Schedule = agent.ZonedSchedule(job.Schedule, s.userZone(r))
	}
	existing.Prompt = job.Prompt
	existing.Provider = job.Provider
	existing.Model = job.Model
	existing.MaxSteps = job.MaxSteps
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if err := s.saveCron(r.Context(), existing); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, toCronJSON(existing))
}

func (s *Server) deleteCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	id := r.PathValue("id")
	_, ok, err := s.findCron(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cron not found"})
		return
	}
	if err := s.Store.DeleteCron(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Cron.Reload(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	id := r.PathValue("id")
	_, ok, err := s.findCron(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cron not found"})
		return
	}
	if err := s.Cron.RunNow(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

func (s *Server) validateCron(req cronRequest, defaultMaxSteps int) (store.CronJob, string) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		return store.CronJob{}, "name must be between 1 and 80 characters"
	}
	schedule := strings.TrimSpace(req.Schedule)
	if err := cron.ValidSchedule(schedule); err != nil {
		return store.CronJob{}, "invalid schedule: " + err.Error()
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return store.CronJob{}, "prompt is required"
	}
	if len(req.Prompt) > 8<<10 {
		return store.CronJob{}, "prompt must be at most 8 KB"
	}
	maxSteps := defaultMaxSteps
	if req.MaxSteps != nil {
		maxSteps = *req.MaxSteps
	}
	if maxSteps < 1 || maxSteps > 50 {
		return store.CronJob{}, "max_steps must be between 1 and 50"
	}
	provider := strings.TrimSpace(req.Provider)
	model := strings.TrimSpace(req.Model)
	if (provider == "") != (model == "") {
		return store.CronJob{}, "provider and model must both be set or both be empty"
	}
	if provider != "" {
		if _, ok := s.Config.Load().Providers[provider]; !ok {
			return store.CronJob{}, "provider is not configured"
		}
	}
	return store.CronJob{
		Name:     name,
		Schedule: schedule,
		Prompt:   req.Prompt,
		Provider: provider,
		Model:    model,
		MaxSteps: maxSteps,
	}, ""
}

func (s *Server) saveCron(ctx context.Context, job store.CronJob) error {
	if err := s.Store.SaveCron(ctx, job); err != nil {
		return err
	}
	return s.Cron.Reload(ctx)
}

func (s *Server) findCron(ctx context.Context, id string) (store.CronJob, bool, error) {
	jobs, err := s.Store.ListCrons(ctx)
	if err != nil {
		return store.CronJob{}, false, err
	}
	for _, j := range jobs {
		if j.ID == id {
			return j, true, nil
		}
	}
	return store.CronJob{}, false, nil
}

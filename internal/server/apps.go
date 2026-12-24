package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/store"
)

type appJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Rev          int        `json:"rev"`
	Card         bool       `json:"card"`
	UpdatedAt    time.Time  `json:"updated_at"`
	Schedule     string     `json:"schedule"`
	Instructions string     `json:"instructions"`
	CronID       string     `json:"cron_id"`
	Paused       bool       `json:"paused"`
	LastRunAt    *time.Time `json:"last_run_at"`
	LastStatus   string     `json:"last_status"`
}

func toAppJSON(a store.App) appJSON {
	j := appJSON{ID: a.ID, Name: a.Name, Rev: a.Rev, Card: a.Card, UpdatedAt: a.UpdatedAt, Schedule: a.Schedule,
		Paused: a.Paused, LastRunAt: a.LastRunAt, LastStatus: a.LastStatus}
	// A job deleted from Scheduled jobs leaves a dangling id behind.
	if a.Schedule != "" {
		j.CronID, j.Instructions = a.CronID, a.Instructions
	}
	return j
}

func appError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, store.ErrAppInput):
		status = http.StatusBadRequest
	case errors.Is(err, store.ErrAppStale):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) appsChanged() {
	if s.Hub != nil {
		s.Hub.Publish(agent.Event{Type: "apps_changed"})
	}
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps(r.Context())
	if err != nil {
		appError(w, err)
		return
	}
	out := make([]appJSON, len(apps))
	for i, a := range apps {
		out[i] = toAppJSON(a)
	}
	writeJSON(w, http.StatusOK, out)
}

// createApp pins an HTML attachment from a chat as a new app.
func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	stored, ok := strings.CutPrefix(req.Path, uploadDir+"/")
	if !ok || !validStoredUploadName(stored) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid attachment path"})
		return
	}
	if s.Agent == nil || s.Agent.Workspace == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace is not available"})
		return
	}
	data, err := s.Agent.Workspace.FileReadBytes(r.Context(), ipc.FileReadBytesRequest{Path: req.Path, MaxBytes: store.MaxAppBytes})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !isHTMLUpload(stored, data) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "only HTML attachments can be pinned"})
		return
	}
	// Each pin is a new app; never silently replace one with the same name.
	name, err := s.freeAppName(r.Context(), req.Name)
	if err != nil {
		appError(w, err)
		return
	}
	a, err := s.Store.SaveApp(r.Context(), "", newID(), name, string(data))
	if err != nil {
		appError(w, err)
		return
	}
	s.appsChanged()
	writeJSON(w, http.StatusCreated, toAppJSON(a))
}

func (s *Server) freeAppName(ctx context.Context, want string) (string, error) {
	apps, err := s.Store.ListApps(ctx)
	if err != nil {
		return "", err
	}
	runes := []rune(strings.TrimSpace(want))
	if len(runes) > store.MaxAppNameRunes-4 {
		runes = runes[:store.MaxAppNameRunes-4]
	}
	want = strings.TrimSpace(string(runes))
	name := want
	for n := 2; ; n++ {
		taken := false
		for _, a := range apps {
			taken = taken || strings.EqualFold(a.Name, name)
		}
		if !taken {
			return name, nil
		}
		name = want + " " + strconv.Itoa(n)
	}
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteApp(r.Context(), r.PathValue("id")); err != nil {
		appError(w, err)
		return
	}
	if s.Cron != nil {
		if err := s.Cron.Reload(r.Context()); err != nil {
			appError(w, err)
			return
		}
	}
	s.appsChanged()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putAppSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailable(w) {
		return
	}
	var req struct {
		Schedule     string `json:"schedule"`
		Instructions string `json:"instructions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	schedule := strings.TrimSpace(req.Schedule)
	if schedule != "" {
		if err := cron.ValidSchedule(schedule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid schedule: " + err.Error()})
			return
		}
	}
	id := r.PathValue("id")
	current, err := s.Store.GetApp(r.Context(), id)
	if err != nil {
		appError(w, err)
		return
	}
	if schedule != current.Schedule {
		schedule = agent.ZonedSchedule(schedule, s.userZone(r))
	}
	job := store.CronJob{ID: newID(), Schedule: schedule}
	if _, err := s.Store.SetAppSchedule(r.Context(), id, job, req.Instructions); err != nil {
		appError(w, err)
		return
	}
	if err := s.Cron.Reload(r.Context()); err != nil {
		appError(w, err)
		return
	}
	a, err := s.Store.GetApp(r.Context(), id)
	if err != nil {
		appError(w, err)
		return
	}
	s.appsChanged()
	writeJSON(w, http.StatusOK, toAppJSON(a))
}

// putAppState stores what the app's page asked to keep. The UI relays it
// from the sandboxed frame; the page itself has no access to the API. base is
// the revision the page last saw; without one the save always wins.
func (s *Server) putAppState(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, store.MaxAppStateBytes+1024)
	var req struct {
		State json.RawMessage `json:"state"`
		Base  *int64          `json:"base"`
	}
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rev, err := s.Store.SetAppState(r.Context(), r.PathValue("id"), string(req.State), req.Base)
	if err != nil {
		appError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"state_rev": rev})
}

// getAppPage serves an app's page under the same sandbox as HTML uploads,
// with the saved state and the save bridge placed ahead of its scripts.
func (s *Server) getAppPage(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.GetApp(r.Context(), r.PathValue("id"))
	if err != nil {
		appError(w, err)
		return
	}
	page := withAppBridge(a.HTML, a.State, a.StateRev)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", htmlUploadCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(page)))
	w.Write([]byte(page))
}

// appThemeScript applies Jammy's colours, which the UI passes in the frame's
// name and again by message when the theme changes. A themed page shows
// Jammy's own background through.
const appThemeScript = `(function(){function paint(m){var t=m&&m.jammyTheme;if(!t)return;var r=document.documentElement;` +
	`["bg","surface","fg","muted","line","accent","accent-2"].forEach(function(n){if(typeof t[n]==="string")r.style.setProperty("--jammy-"+n,t[n])});` +
	`r.style.setProperty("--jammy-backdrop","transparent");if(t.scheme==="light"||t.scheme==="dark")r.style.colorScheme=t.scheme}` +
	`try{paint(JSON.parse(window.name))}catch(e){}addEventListener("message",function(e){if(e.source===parent)paint(e.data)})})()`

// appHeightScript tells the frame around the page how tall its content is, so a
// simple app's card can fit it.
const appHeightScript = `(function(){if(parent===window)return;var last=0;function tell(){var d=document.documentElement,b=document.body;if(!b)return;` +
	`var h=d.scrollWidth>d.clientWidth+1?1e4:d.scrollHeight>d.clientHeight?d.scrollHeight:Math.ceil(b.getBoundingClientRect().bottom+(parseFloat(getComputedStyle(b).marginBottom)||0));` +
	`if(h!==last){last=h;parent.postMessage({jammyHeight:h},"*")}}` +
	`addEventListener("load",function(){tell();new ResizeObserver(tell).observe(document.body)})})()`

// appBaseStyle is what a page looks like until its own styles say otherwise,
// which they do by coming later with the same low specificity.
const appBaseStyle = "<style>html{color-scheme:light dark;background:var(--jammy-backdrop,Canvas);color:var(--jammy-fg,CanvasText);" +
	"scrollbar-width:thin;scrollbar-color:rgb(128 128 128/.45) transparent}</style>"

// withAppBridge inserts window.jammy after the doctype (so the page keeps its
// rendering mode). state is stored JSON and is escaped so it cannot close the
// script element.
func withAppBridge(html, state string, stateRev int64) string {
	if !json.Valid([]byte(state)) {
		state = "null"
	}
	var safe strings.Builder
	for _, r := range state {
		switch r {
		case '<', '>', '&', '\u2028', '\u2029':
			safe.WriteString(`\u`)
			hex := strconv.FormatInt(int64(r), 16)
			safe.WriteString(strings.Repeat("0", 4-len(hex)) + hex)
		default:
			safe.WriteRune(r)
		}
	}
	bridge := "<script>window.jammy=Object.freeze({state:" + safe.String() +
		",save:function(v){parent.postMessage({jammyState:v,jammyRev:" + strconv.FormatInt(stateRev, 10) + "},\"*\")}});" + appHeightScript + ";" + appThemeScript + "</script>" + appBaseStyle
	trimmed := strings.TrimLeft(html, " \t\r\n\ufeff")
	if len(trimmed) > 9 && strings.EqualFold(trimmed[:9], "<!doctype") {
		if end := strings.IndexByte(trimmed, '>'); end >= 0 {
			return trimmed[:end+1] + bridge + trimmed[end+1:]
		}
	}
	return "<!DOCTYPE html>" + bridge + html
}

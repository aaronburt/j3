package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/store"
)

// goalNotesShown is how much of each goal's progress log the API returns.
const goalNotesShown = 40

// GoalControl starts a goal check-in on demand.
type GoalControl interface {
	CheckNow(id string) error
	// Wake starts work on the goal if it has something to do now.
	Wake(id string)
}

type goalNoteJSON struct {
	ID        int64      `json:"id"`
	Note      string     `json:"note"`
	Summary   string     `json:"summary"`
	Steps     []string   `json:"steps"`
	CheckinAt *time.Time `json:"checkin_at"`
	CreatedAt time.Time  `json:"created_at"`
}

type goalJSON struct {
	ID           string           `json:"id"`
	Title        string           `json:"title"`
	Objective    string           `json:"objective"`
	Instructions string           `json:"instructions"`
	Plan         []store.GoalStep `json:"plan"`
	Schedule     string           `json:"schedule"`
	Status       string           `json:"status"`
	Question     string           `json:"question"`
	// Card asks Question, in the goal's chat. It is left out when there is none.
	Card *agent.CardView `json:"card,omitempty"`
	// Deadline is a date (YYYY-MM-DD), "none", or empty while nobody has said.
	Deadline    string `json:"deadline"`
	DeadlineWhy string `json:"deadline_why"`
	// Answer is Jammy's best answer so far.
	Answer          string         `json:"answer"`
	AnswerDetail    string         `json:"answer_detail"`
	AnsweredAt      *time.Time     `json:"answered_at"`
	SessionID       string         `json:"session_id"`
	NextCheckAt     *time.Time     `json:"next_check_at"`
	ResumeAt        *time.Time     `json:"resume_at"`
	LastCheckAt     *time.Time     `json:"last_check_at"`
	LastCheckStatus string         `json:"last_check_status"`
	Notes           []goalNoteJSON `json:"notes"`
}

// goalRequest changes only the fields that are present.
type goalRequest struct {
	Title     *string `json:"title"`
	Objective *string `json:"objective"`
	// Instructions is how check-ins should work; the goal's card leaves it out.
	Instructions *string           `json:"instructions"`
	Plan         *[]store.GoalStep `json:"plan"`
	Schedule     *string           `json:"schedule"`
	Status       *string           `json:"status"`
	Deadline     *string           `json:"deadline"`
}

func (req goalRequest) apply(g *store.Goal) {
	// What the user typed is not to be rewritten afterwards.
	if (req.Title != nil && *req.Title != g.Title) || (req.Objective != nil && *req.Objective != g.Objective) {
		g.NeedsTidy = false
	}
	if req.Title != nil {
		g.Title = *req.Title
	}
	if req.Objective != nil {
		g.Objective = *req.Objective
	}
	if req.Instructions != nil {
		g.Instructions = *req.Instructions
	}
	if req.Plan != nil {
		// What the assistant noted on a step stays while its text does. Proof goes
		// with the tick it was given for.
		old := g.Plan
		g.Plan = make([]store.GoalStep, len(*req.Plan))
		for i, st := range *req.Plan {
			g.Plan[i] = store.GoalStep{Text: st.Text, Done: st.Done}
			if j := slices.IndexFunc(old, func(o store.GoalStep) bool { return o.Text == st.Text && o.Done == st.Done }); j >= 0 {
				g.Plan[i] = old[j]
			}
		}
	}
	if req.Schedule != nil {
		g.Schedule = *req.Schedule
	}
	if req.Status != nil {
		g.Status = *req.Status
	}
	if req.Deadline != nil && *req.Deadline != g.Deadline {
		g.Deadline, g.DeadlineWhy = *req.Deadline, ""
	}
}

func (s *Server) toGoalJSON(ctx context.Context, g store.Goal) (goalJSON, error) {
	notes, err := s.Store.GoalNotes(ctx, g.ID, goalNotesShown)
	if err != nil {
		return goalJSON{}, err
	}
	out := goalJSON{
		ID: g.ID, Title: g.Title, Objective: g.Objective, Instructions: g.Instructions, Plan: g.Plan, Schedule: g.Schedule,
		Status: g.Status, Question: g.Question, SessionID: g.SessionID,
		NextCheckAt: g.NextCheckAt, ResumeAt: g.ContinuesAt(), LastCheckAt: g.LastCheckAt, LastCheckStatus: g.LastCheckStatus,
		Deadline: g.Deadline, DeadlineWhy: g.DeadlineWhy, Answer: g.Answer, AnswerDetail: g.AnswerDetail, AnsweredAt: g.AnsweredAt,
		Notes: make([]goalNoteJSON, len(notes)),
	}
	if g.Question != "" && g.CardID != "" {
		rows, err := s.Store.Messages(ctx, g.SessionID, 0)
		if err != nil {
			return goalJSON{}, err
		}
		out.Card = agent.GoalCard(g, rows)
	}
	if out.Plan == nil {
		out.Plan = []store.GoalStep{}
	}
	for i, n := range notes {
		out.Notes[i] = goalNoteJSON{n.ID, n.Note, n.Summary, append([]string{}, n.Steps...), n.CheckinAt, n.CreatedAt}
	}
	return out, nil
}

// wakeGoal starts work on g now rather than at the next heartbeat.
func (s *Server) wakeGoal(g store.Goal) {
	if s.Goals != nil && g.ContinuesAt() != nil {
		s.Goals.Wake(g.ID)
	}
}

// wakeGoalOf does so for the goal of a chat whose turn has just ended: the user
// may have answered what it was waiting for.
func (s *Server) wakeGoalOf(sessionID string) {
	if s.Store == nil {
		return
	}
	if g, err := s.Store.GoalBySession(context.Background(), sessionID); err == nil {
		s.wakeGoal(g)
	}
}

func (s *Server) writeGoal(w http.ResponseWriter, r *http.Request, status int, g store.Goal) {
	out, err := s.toGoalJSON(r.Context(), g)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, status, out)
}

func decodeGoal(w http.ResponseWriter, r *http.Request) (goalRequest, bool) {
	var req goalRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return req, false
	}
	return req, true
}

func (s *Server) listGoals(w http.ResponseWriter, r *http.Request) {
	goals, err := s.Store.ListGoals(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]goalJSON, len(goals))
	for i, g := range goals {
		if out[i], err = s.toGoalJSON(r.Context(), g); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createGoal(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeGoal(w, r)
	if !ok {
		return
	}
	g := store.Goal{ID: newID(), Status: store.GoalActive}
	req.apply(&g)
	g.Schedule = agent.ZonedSchedule(g.Schedule, s.userZone(r))
	now := time.Now().UTC()
	if err := agent.NormalizeGoal(&g, now); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	agent.ReviveGoal(store.Goal{}, &g, now)
	rc := s.Config.Load()
	if rc.DefaultProvider == "" || rc.DefaultModel == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no default provider or model configured"})
		return
	}
	var err error
	if g.SessionID, err = agent.NewGoalSession(r.Context(), s.Store, g.Title, rc.DefaultProvider, rc.DefaultModel); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.CreateGoal(r.Context(), g); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.publishSessionsChanged(g.SessionID)
	s.wakeGoal(g)
	s.writeGoal(w, r, http.StatusCreated, g)
}

func (s *Server) updateGoal(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeGoal(w, r)
	if !ok {
		return
	}
	var invalid error
	revived := false
	zone := s.userZone(r)
	g, err := s.Store.MutateGoal(r.Context(), r.PathValue("id"), func(g *store.Goal) (string, error) {
		before, now := *g, time.Now().UTC()
		req.apply(g)
		if strings.TrimSpace(g.Schedule) != before.Schedule {
			g.Schedule = agent.ZonedSchedule(g.Schedule, zone)
		}
		if invalid = agent.NormalizeGoal(g, now); invalid != nil {
			return "", invalid
		}
		// Only a new schedule or status moves a pending check-in.
		if g.Schedule == strings.TrimSpace(before.Schedule) && g.Status == before.Status {
			g.NextCheckAt = before.NextCheckAt
		}
		revived = agent.ReviveGoal(before, g, now)
		return "", nil
	})
	switch {
	case invalid != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": invalid.Error()})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "goal not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		if revived {
			s.wakeGoal(g)
		}
		s.writeGoal(w, r, http.StatusOK, g)
	}
}

func (s *Server) deleteGoal(w http.ResponseWriter, r *http.Request) {
	err := s.Store.DeleteGoal(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "goal not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) checkGoal(w http.ResponseWriter, r *http.Request) {
	if s.Goals == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "goal check-ins unavailable"})
		return
	}
	err := s.Goals.CheckNow(r.PathValue("id"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "goal not found"})
	case errors.Is(err, agent.ErrTurnAlreadyRunning):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a turn is already running in this goal's chat"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
	}
}

// DeliverCheckin tells the user about a finished check-in. The report is
// already in the goal's chat; a run with nothing new stays quiet.
func (s *Server) DeliverCheckin(res cron.Checkin) {
	title, kind := "", ""
	switch {
	case strings.HasPrefix(res.Status, "error: "):
		title, kind = "Jammy check-in failed", "goal_failed"
	case res.Goal.Question != "" && !res.AlreadyAsked:
		title, kind = "Jammy needs your answer", store.NoticeQuestion
	case res.Report != "":
		title, kind = "Jammy checked in on a goal", "goal_report"
	default:
		return
	}
	// Only the goal's name: a notification may pass through a public server.
	s.notify(title, res.Goal.Title, "id="+res.Goal.SessionID)
	s.addNotice(store.Notice{Key: "goal:" + res.Goal.ID, Kind: kind, Title: res.Goal.Title, SessionID: res.Goal.SessionID})
}

package server

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/store"
)

const (
	reportRetry = 5 * time.Second
	reportTries = 24
)

// DeliverScheduled posts a run's report to the chat that scheduled it and
// notifies the user. A run with nothing new stays quiet.
func (s *Server) DeliverScheduled(ctx context.Context, res cron.Result) {
	if strings.HasPrefix(res.Status, "error: ") {
		s.notify("Jammy job failed", res.Job.Name, "id="+res.SessionID)
		s.addNotice(store.Notice{Key: "job:" + res.Job.ID, Kind: "job_failed", Title: res.Job.Name, SessionID: res.SessionID})
		return
	}
	if res.Report == "" || s.Agent == nil {
		return
	}
	target := res.SessionID
	if res.Job.SessionID != "" {
		for try := 0; ; try++ {
			err := s.Agent.PostReport(ctx, res.Job.SessionID, res.Job.Name, res.Report, s.publish)
			if err == nil {
				target = res.Job.SessionID
				break
			}
			if !errors.Is(err, agent.ErrTurnAlreadyRunning) || try >= reportTries {
				// The report is still in the job's own session.
				log.Printf("cron %s: post report: %v", res.Job.ID, err)
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(reportRetry):
			}
		}
	}
	s.notify("Jammy has a report", res.Job.Name, "id="+target)
	s.addNotice(store.Notice{Key: "job:" + res.Job.ID, Kind: "report", Title: res.Job.Name, SessionID: target})
}

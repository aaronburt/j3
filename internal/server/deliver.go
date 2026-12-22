package server

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/cron"
)

const (
	reportRetry = 5 * time.Second
	reportTries = 24
)

// DeliverScheduled posts a run's report to the chat that scheduled it. A run
// with nothing new stays quiet.
func (s *Server) DeliverScheduled(ctx context.Context, res cron.Result) {
	if res.Report == "" || res.Job.SessionID == "" || s.Agent == nil {
		return
	}
	for try := 0; ; try++ {
		err := s.Agent.PostReport(ctx, res.Job.SessionID, res.Job.Name, res.Report, s.publish)
		if err == nil {
			return
		}
		if !errors.Is(err, agent.ErrTurnAlreadyRunning) || try >= reportTries {
			// The report is still in the job's own session.
			log.Printf("cron %s: post report: %v", res.Job.ID, err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(reportRetry):
		}
	}
}

func (s *Server) publish(e agent.Event) {
	if s.Hub != nil {
		s.Hub.Publish(e)
	}
}

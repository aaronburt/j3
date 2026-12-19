package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/proxy"
)

func TestHealthHandler(t *testing.T) {
	ok := healthHandler(func(context.Context) (ipc.HealthResponse, error) { return ipc.HealthResponse{}, nil })
	rec := httptest.NewRecorder()
	ok.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthy: %d", rec.Code)
	}

	bad := healthHandler(func(context.Context) (ipc.HealthResponse, error) {
		return ipc.HealthResponse{}, errors.New("socket gone")
	})
	rec = httptest.NewRecorder()
	bad.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("degraded: %d", rec.Code)
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "degraded" || body["workspace_error"] != "socket gone" {
		t.Fatalf("body = %v", body)
	}
}

type blockingLogger struct {
	release chan struct{}
	mu      sync.Mutex
	logged  int
}

func (b *blockingLogger) LogEgress(context.Context, string, string, string, bool) error {
	<-b.release
	b.mu.Lock()
	b.logged++
	b.mu.Unlock()
	return nil
}

func TestEgressAuditorDropsWhenFull(t *testing.T) {
	db := &blockingLogger{release: make(chan struct{})}
	a := newEgressAuditor(db)
	total := cap(a.events) + 50
	for range total {
		a.record(proxy.Event{Host: "example.com"})
	}
	close(db.release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.close(ctx)
	db.mu.Lock()
	defer db.mu.Unlock()
	// The buffer holds cap(a.events) events, plus at most one already taken
	// by the writer. The rest must have been dropped, not blocked on.
	if db.logged < cap(a.events) || db.logged > cap(a.events)+1 {
		t.Fatalf("logged %d of %d events, want %d or %d", db.logged, total, cap(a.events), cap(a.events)+1)
	}
}

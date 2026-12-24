//go:build live

package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func liveFetcher(t *testing.T) *Fetcher {
	t.Helper()
	cdpURL := os.Getenv("JAMMY_BROWSER_CDP")
	if cdpURL == "" {
		cdpURL = "http://127.0.0.1:9222"
	}
	return &Fetcher{CDPURL: cdpURL}
}

func TestLiveFetchRenderedPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><html><head><title>Live Title</title></head><body><div id="out">loading</div><script>document.getElementById("out").textContent="rendered content";</script></body></html>`))
	}))
	defer srv.Close()

	page, err := liveFetcher(t).Fetch(context.Background(), srv.URL+"/page")
	if err != nil {
		t.Fatal(err)
	}
	if page.Status != 200 {
		t.Fatalf("status = %d, want 200", page.Status)
	}
	if page.Title != "Live Title" {
		t.Fatalf("title = %q, want Live Title", page.Title)
	}
	if !strings.Contains(page.Text, "rendered content") {
		t.Fatalf("text = %q, want rendered content", page.Text)
	}
	if strings.Contains(page.Text, "loading") {
		t.Fatalf("text contains pre-script content: %q", page.Text)
	}
}

func TestLiveFetchNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`<html><head><title>Missing</title></head><body>nope</body></html>`))
	}))
	defer srv.Close()

	page, err := liveFetcher(t).Fetch(context.Background(), srv.URL+"/missing")
	if err != nil {
		t.Fatal(err)
	}
	if page.Status != 404 {
		t.Fatalf("status = %d, want 404", page.Status)
	}
	if page.Title != "Missing" {
		t.Fatalf("title = %q, want Missing", page.Title)
	}
}

func TestLiveFetchBlockedByTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<html><head><title>Just a moment...</title></head><body>secret challenge body</body></html>`))
	}))
	defer srv.Close()

	page, err := liveFetcher(t).Fetch(context.Background(), srv.URL+"/blocked")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
	if page.Text != "" || page.Title != "" {
		t.Fatalf("blocked page leaked fields: %+v", page)
	}
}

func TestLiveFetchBlockedByChallengePlatform(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`<html><head><title>Checking</title></head><body><script src="https://challenges.cloudflare.com/cdn-cgi/challenge-platform/x.js"></script>secret body</body></html>`))
	}))
	defer srv.Close()

	_, err := liveFetcher(t).Fetch(context.Background(), srv.URL+"/blocked")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
}

func TestLiveFetchBlockedByCaptchaFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`<html><head><title>Slow down</title></head><body><iframe src="https://www.google.com/recaptcha/api2/anchor"></iframe>secret body</body></html>`))
	}))
	defer srv.Close()

	_, err := liveFetcher(t).Fetch(context.Background(), srv.URL+"/blocked")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
}

type memoryList map[string]bool

func (m memoryList) IsBotBlocked(_ context.Context, host string) (bool, error) { return m[host], nil }
func (m memoryList) AddBotBlock(_ context.Context, host string) error {
	m[host] = true
	return nil
}

func TestLiveFetchListsBotWallAndStaysAway(t *testing.T) {
	visits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wall" {
			visits++
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<html><head><title>Denied</title></head><body>Please verify you are a human.</body></html>`))
	}))
	defer srv.Close()

	f := liveFetcher(t)
	list := memoryList{}
	f.Blocks = list
	for range 2 {
		if _, err := f.Fetch(context.Background(), srv.URL+"/wall"); !errors.Is(err, ErrBlocked) {
			t.Fatalf("err = %v, want ErrBlocked", err)
		}
	}
	if visits != 1 || !list["127.0.0.1"] {
		t.Fatalf("visits = %d, list = %v", visits, list)
	}
}

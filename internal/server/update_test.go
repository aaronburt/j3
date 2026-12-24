package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func fakeUpdater(t *testing.T, posts *int) *Updater {
	t.Helper()
	path := filepath.Join(t.TempDir(), "u.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			*posts++
			w.WriteHeader(http.StatusAccepted)
		}
		w.Write([]byte(`{"phase":"idle"}`))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return NewUpdater(path)
}

func postUpdateRequest(s *Server, contentType, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/update", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	s.postUpdate(rec, req)
	return rec
}

func TestUpdateAPI(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v1.41"}`))
	}))
	defer github.Close()
	posts := 0
	s := &Server{Version: "1.40", Updater: fakeUpdater(t, &posts)}
	s.releases.url = github.URL

	rec := httptest.NewRecorder()
	s.getUpdate(rec, httptest.NewRequest("GET", "/api/update", nil))
	var got updateJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Current != "1.40" || got.Latest != "1.41" || !got.Newer {
		t.Fatalf("got %+v", got)
	}

	if rec := postUpdateRequest(s, "text/plain", `{}`); rec.Code != 415 {
		t.Fatalf("form post: %d", rec.Code)
	}
	turn := s.live.begin("chat", context.CancelFunc(func() {}))
	if rec := postUpdateRequest(s, "application/json", `{}`); rec.Code != 409 || posts != 0 {
		t.Fatalf("while replying: %d, %d posts", rec.Code, posts)
	}
	if rec := postUpdateRequest(s, "application/json", `{"force":true}`); rec.Code != 202 || posts != 1 {
		t.Fatalf("forced: %d, %d posts", rec.Code, posts)
	}
	s.live.endTurn("chat", turn)
	if rec := postUpdateRequest(s, "application/json", `{}`); rec.Code != 202 || posts != 2 {
		t.Fatalf("idle: %d, %d posts", rec.Code, posts)
	}
}

// With the updater off, core neither offers updates nor asks GitHub.
func TestUpdateAPIWithoutUpdater(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("asked for releases")
	}))
	defer github.Close()
	s := &Server{Version: "1.40", Updater: NewUpdater(filepath.Join(t.TempDir(), "none.sock"))}
	s.releases.url = github.URL
	rec := httptest.NewRecorder()
	s.getUpdate(rec, httptest.NewRequest("GET", "/api/update", nil))
	if body := strings.TrimSpace(rec.Body.String()); body != `{"current":"1.40","enabled":false}` {
		t.Fatalf("got %s", body)
	}
	if rec := postUpdateRequest(s, "application/json", `{}`); rec.Code != 409 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestUpdateNeedsFullAccess(t *testing.T) {
	for _, scope := range []string{"read", "chat"} {
		if (principal{scope: scope}).allows("POST", "/api/update") {
			t.Errorf("a %s key may start an update", scope)
		}
	}
}

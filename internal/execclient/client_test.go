package execclient

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

func fakeExecd(t *testing.T, mux *http.ServeMux) *Client {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "execd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return New(sock)
}

func ndjson(lines ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, l := range lines {
			w.Write([]byte(l + "\n"))
		}
	}
}

func TestExecStreamHappyPath(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec", ndjson(
		`{"stream":"stdout","data":"a"}`,
		`{"stream":"stderr","data":"b"}`,
		`{"stream":"exit","exit_code":3,"log_path":"/tmp/x.log"}`,
	))
	c := fakeExecd(t, mux)
	var got []string
	final, err := c.ExecStream(context.Background(), ipc.ExecRequest{Command: "x"}, func(ch ipc.ExecChunk) {
		got = append(got, ch.Stream+":"+ch.Data)
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "stdout:a,stderr:b" || final.ExitCode == nil || *final.ExitCode != 3 || final.LogPath != "/tmp/x.log" {
		t.Fatalf("got %v %+v", got, final)
	}
}

func TestExecStreamHostile(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"bad json":       ndjson(`{"stream":"stdout","data":`),
		"unknown stream": ndjson(`{"stream":"evil","data":"x"}`),
		"no final chunk": ndjson(`{"stream":"stdout","data":"x"}`),
		"huge line": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"stream":"stdout","data":"` + strings.Repeat("a", maxLineBytes+10) + `"}` + "\n"))
		},
		"endless stream": func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				if _, err := w.Write([]byte(`{"stream":"stdout","data":""}` + "\n")); err != nil {
					return
				}
			}
		},
		"too many bytes": func(w http.ResponseWriter, r *http.Request) {
			line := `{"stream":"stdout","data":"` + strings.Repeat("a", 100000) + `"}` + "\n"
			for i := 0; i < 100; i++ {
				w.Write([]byte(line))
			}
		},
		"error status": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			json.NewEncoder(w).Encode(ipc.ErrorResponse{Error: "boom"})
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /exec", h)
			c := fakeExecd(t, mux)
			done := make(chan error, 1)
			go func() {
				_, err := c.ExecStream(context.Background(), ipc.ExecRequest{Command: "x", TimeoutSec: 5}, func(ipc.ExecChunk) {})
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected error")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("hung")
			}
		})
	}
}

func TestLimitErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stream":"stdout","data":"` + strings.Repeat("a", maxLineBytes+10) + `"}` + "\n"))
	})
	c := fakeExecd(t, mux)
	_, err := c.ExecStream(context.Background(), ipc.ExecRequest{Command: "x"}, func(ipc.ExecChunk) {})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
}

func TestUnaryHostile(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /fs/read", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"content":"` + strings.Repeat("a", maxBodyBytes) + `"}`))
	})
	mux.HandleFunc("POST /fs/search", func(w http.ResponseWriter, r *http.Request) {
		var res ipc.FileSearchResponse
		for i := 0; i < maxMatches+1; i++ {
			res.Matches = append(res.Matches, ipc.FileMatch{Path: "p", Line: i})
		}
		json.NewEncoder(w).Encode(res)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not json"))
	})
	c := fakeExecd(t, mux)
	if _, err := c.FileRead(context.Background(), ipc.FileReadRequest{Path: "/x"}); !errors.Is(err, ErrLimit) {
		t.Errorf("read: %v", err)
	}
	if _, err := c.FileSearch(context.Background(), ipc.FileSearchRequest{Pattern: "x"}); !errors.Is(err, ErrLimit) {
		t.Errorf("search: %v", err)
	}
	if _, err := c.Health(context.Background()); err == nil {
		t.Error("health: expected error")
	}
}

func TestUnaryHappyPath(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(ipc.HealthResponse{Status: "ok", UptimeSec: 7})
	})
	mux.HandleFunc("POST /fs/write", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{}"))
	})
	mux.HandleFunc("POST /fs/patch", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(ipc.ErrorResponse{Error: "no match"})
	})
	c := fakeExecd(t, mux)
	h, err := c.Health(context.Background())
	if err != nil || h.Status != "ok" || h.UptimeSec != 7 {
		t.Fatalf("health: %+v %v", h, err)
	}
	if err := c.FileWrite(context.Background(), ipc.FileWriteRequest{Path: "/x"}); err != nil {
		t.Fatal(err)
	}
	if err := c.FilePatch(context.Background(), ipc.FilePatchRequest{Path: "/x"}); err == nil || !strings.Contains(err.Error(), "no match") {
		t.Fatalf("patch: %v", err)
	}
}

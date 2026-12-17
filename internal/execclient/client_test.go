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

	"github.com/coder/websocket"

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

func TestDialPTY(t *testing.T) {
	textFrames := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pty/{id}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			typ, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			switch typ {
			case websocket.MessageBinary:
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				err := conn.Write(ctx, websocket.MessageBinary, append([]byte("echo:"), data...))
				cancel()
				if err != nil {
					return
				}
			case websocket.MessageText:
				textFrames <- string(data)
			}
		}
	})
	c := fakeExecd(t, mux)
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	conn, err := c.DialPTY(dialCtx, "main")
	dialCancel()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(data) != "echo:ls\n" {
		t.Fatalf("%v %q %v", typ, data, err)
	}
	resize := `{"type":"resize","cols":100,"rows":30}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(resize)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-textFrames:
		if got != resize {
			t.Fatalf("got %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no resize frame")
	}
	for _, id := range []string{"", "bad.id", "has space", strings.Repeat("a", 33)} {
		if _, err := c.DialPTY(ctx, id); err == nil {
			t.Fatalf("id %q accepted", id)
		}
	}
}

func TestDialPTYErrorStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pty/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(ipc.ErrorResponse{Error: "too many pty sessions"})
	})
	c := fakeExecd(t, mux)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.DialPTY(ctx, "main"); err == nil || !strings.Contains(err.Error(), "too many pty sessions") {
		t.Fatalf("got %v", err)
	}
}

func TestDialPTYHostileFrame(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pty/{id}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageBinary, make([]byte, maxPTYFrameBytes+1)); err != nil {
			return
		}
		conn.Read(ctx)
	})
	c := fakeExecd(t, mux)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := c.DialPTY(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if _, _, err := conn.Read(ctx); !errors.Is(err, websocket.ErrMessageTooBig) {
		t.Fatalf("got %v", err)
	}
}

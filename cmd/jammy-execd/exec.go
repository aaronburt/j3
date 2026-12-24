package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	outputDir      = "/tmp/jammy-outputs"
	maxStreamBytes = 1 << 20
	maxLogBytes    = 32 << 20
	readBufBytes   = 32 << 10
	defaultCwd     = "/workspace"

	// Retention for exec logs in outputDir. Older logs are pruned before
	// each new exec so the directory cannot grow without bound.
	maxKeptLogs     = 50
	maxKeptLogBytes = 256 << 20
	maxLogAge       = 24 * time.Hour
)

type execStream struct {
	mu      sync.Mutex
	enc     *json.Encoder
	flusher http.Flusher
	log     *os.File
	id      string
	logged  int64
	sent    int
	dropped bool
}

func (s *execStream) emit(stream string, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logged < maxLogBytes {
		roomLog := int(min(int64(len(p)), maxLogBytes-s.logged))
		if n, _ := s.log.Write(p[:roomLog]); n > 0 {
			s.logged += int64(n)
		}
	}
	if s.sent >= maxStreamBytes {
		s.dropped = true
		return
	}
	room := maxStreamBytes - s.sent
	if len(p) > room {
		p = p[:room]
		s.dropped = true
	}
	s.sent += len(p)
	s.enc.Encode(ipc.ExecChunk{Stream: stream, Data: string(p)})
	s.flusher.Flush()
}

func (s *execStream) final(chunk ipc.ExecChunk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	chunk.Truncated = s.dropped
	chunk.LogPath = s.log.Name()
	s.enc.Encode(chunk)
	s.flusher.Flush()
}

func newExecID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// command builds the process for req. Argv is looked up in /usr/bin by name,
// never through PATH, which the workspace can change.
func command(req ipc.ExecRequest) *exec.Cmd {
	if len(req.Argv) == 0 {
		return exec.Command("bash", "-lc", req.Command)
	}
	return exec.Command("/usr/bin/"+filepath.Base(req.Argv[0]), req.Argv[1:]...)
}

func (d *daemon) exec(w http.ResponseWriter, r *http.Request) {
	var req ipc.ExecRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Command) == "" {
		writeJSON(w, http.StatusBadRequest, ipc.ErrorResponse{Error: "command is required"})
		return
	}
	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = ipc.DefaultTimeoutSec
	}
	timeout = min(timeout, ipc.MaxTimeoutSec)
	cwd := req.Cwd
	if cwd == "" {
		cwd = defaultCwd
	}

	d.runLogged(w, func(out *execStream) { d.run(r.Context(), req, cwd, timeout, out) })
}

// runLogged streams fn's output as NDJSON and keeps a copy in the log folder.
func (d *daemon) runLogged(w http.ResponseWriter, fn func(out *execStream)) {
	// The workspace user reads full logs when execd is not the same user.
	dirMode, logMode := os.FileMode(0o700), os.FileMode(0o600)
	if d.user != nil {
		dirMode, logMode = 0o755, 0o644
	}
	if err := os.MkdirAll(d.logDir, dirMode); err != nil {
		writeJSON(w, http.StatusInternalServerError, ipc.ErrorResponse{Error: err.Error()})
		return
	}
	pruneExecLogs(d.logDir, time.Now())
	id := newExecID()
	logFile, err := os.OpenFile(filepath.Join(d.logDir, id+".log"), os.O_CREATE|os.O_WRONLY|os.O_EXCL|syscall.O_NOFOLLOW, logMode)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ipc.ErrorResponse{Error: err.Error()})
		return
	}
	defer logFile.Close()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, ipc.ErrorResponse{Error: "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	fn(&execStream{enc: json.NewEncoder(w), flusher: flusher, log: logFile, id: id})
}

func (d *daemon) run(parent context.Context, req ipc.ExecRequest, cwd string, timeout int, out *execStream) {
	id := out.id
	ctx, cancel := context.WithTimeout(parent, time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := command(req)
	cmd.Dir = cwd
	env := os.Environ()
	for k, v := range req.Env {
		if k == "JAMMY_EXEC_ID" {
			continue
		}
		env = append(env, k+"="+v)
	}
	cmd.Env = append(env, "JAMMY_EXEC_ID="+id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	d.user.apply(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: err.Error()})
		return
	}
	pgid := cmd.Process.Pid
	untrack := d.track(pgid)
	defer untrack()

	var readers sync.WaitGroup
	pump := func(name string, rd interface{ Read([]byte) (int, error) }) {
		defer readers.Done()
		buf := make([]byte, readBufBytes)
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				out.emit(name, buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	readers.Add(2)
	go pump(ipc.StreamStdout, stdout)
	go pump(ipc.StreamStderr, stderr)

	var (
		reapMu sync.Mutex
		reaped bool
		done   = make(chan struct{})
	)
	go func() {
		select {
		case <-ctx.Done():
			reapMu.Lock()
			if !reaped {
				d.kill(pgid, id)
			}
			reapMu.Unlock()
		case <-done:
		}
	}()

	readers.Wait()
	reapMu.Lock()
	waitErr := cmd.Wait()
	reaped = true
	reapMu.Unlock()
	close(done)

	if ctx.Err() != nil {
		msg := "timed out after " + strconv.Itoa(timeout) + "s"
		if errors.Is(ctx.Err(), context.Canceled) {
			msg = "cancelled"
		}
		out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: msg})
		return
	}
	code := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = ee.ExitCode()
		} else {
			out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: waitErr.Error()})
			return
		}
	}
	out.final(ipc.ExecChunk{Stream: ipc.StreamExit, ExitCode: &code})
}

// pruneExecLogs deletes exec logs in dir that are older than maxLogAge, or
// that fall outside the newest maxKeptLogs files or maxKeptLogBytes bytes.
// It is best effort: errors are ignored.
func pruneExecLogs(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type logInfo struct {
		path string
		mod  time.Time
		size int64
	}
	logs := make([]logInfo, 0, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		logs = append(logs, logInfo{path: filepath.Join(dir, e.Name()), mod: info.ModTime(), size: info.Size()})
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].mod.After(logs[j].mod) })
	var (
		kept      int
		keptBytes int64
		full      bool
	)
	for _, l := range logs {
		if !full && (kept >= maxKeptLogs || keptBytes+l.size > maxKeptLogBytes) {
			full = true
		}
		if full || now.Sub(l.mod) > maxLogAge {
			os.Remove(l.path)
			continue
		}
		kept++
		keptBytes += l.size
	}
}

// kill ends an exec: its process group, then anything it started that left the
// group, found by the exec's mark in the environment.
func (d *daemon) kill(pgid int, id string) {
	syscall.Kill(-pgid, syscall.SIGKILL)
	if d.user == nil {
		killMarked(id)
		return
	}
	// Root without CAP_SYS_PTRACE cannot read another user's environment, so
	// look as that user.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd, err := d.user.helper(ctx, reapArg, id)
	if err == nil {
		err = cmd.Run()
	}
	if err != nil {
		log.Printf("reap: %v", err)
	}
}

func killMarked(id string) {
	marker := []byte("JAMMY_EXEC_ID=" + id)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			if bytes.Equal(kv, marker) {
				syscall.Kill(pid, syscall.SIGKILL)
				break
			}
		}
	}
}

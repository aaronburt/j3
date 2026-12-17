package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/coder/websocket"
	"github.com/creack/pty"
)

const (
	ptyRingBytes    = 64 << 10
	ptyFrameBytes   = 16 << 10
	maxPTYSessions  = 4
	ptyDefaultCols  = 80
	ptyDefaultRows  = 24
	ptyMinDimension = 1
	ptyMaxDimension = 500
	ptyWriteTimeout = 5 * time.Second
	ptyReadBufBytes = 32 << 10
)

var (
	ptyIDPattern   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	errTooManyPTYs = errors.New("too many pty sessions")
)

type ringBuffer struct {
	buf []byte
	max int
}

func newRingBuffer(max int) *ringBuffer {
	return &ringBuffer{buf: make([]byte, 0, max), max: max}
}

func (r *ringBuffer) Write(p []byte) {
	if r.max <= 0 {
		return
	}
	if len(p) >= r.max {
		r.buf = append(r.buf[:0], p[len(p)-r.max:]...)
		return
	}
	if over := len(r.buf) + len(p) - r.max; over > 0 {
		n := copy(r.buf, r.buf[over:])
		r.buf = r.buf[:n]
	}
	r.buf = append(r.buf, p...)
}

func (r *ringBuffer) Bytes() []byte {
	return r.buf
}

type ptySession struct {
	id   string
	ptmx *os.File
	pgid int
	ring *ringBuffer
	wait chan struct{}

	mu       sync.Mutex
	attached *websocket.Conn
	exited   bool
}

type ptyRegistry struct {
	mu       sync.Mutex
	sessions map[string]*ptySession
}

func newPTYRegistry() *ptyRegistry {
	return &ptyRegistry{sessions: map[string]*ptySession{}}
}

func (r *ptyRegistry) getOrStart(id string) (*ptySession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[id]; ok {
		s.mu.Lock()
		exited := s.exited
		s.mu.Unlock()
		if !exited {
			return s, nil
		}
		delete(r.sessions, id)
	}
	if len(r.sessions) >= maxPTYSessions {
		return nil, errTooManyPTYs
	}
	s, err := startPTY(id, r)
	if err != nil {
		return nil, err
	}
	r.sessions[id] = s
	return s, nil
}

func (r *ptyRegistry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions)
}

func (r *ptyRegistry) killAll() {
	r.mu.Lock()
	sessions := make([]*ptySession, 0, len(r.sessions))
	for _, s := range r.sessions {
		sessions = append(sessions, s)
	}
	r.mu.Unlock()
	for _, s := range sessions {
		syscall.Kill(-s.pgid, syscall.SIGKILL)
		s.ptmx.Close()
	}
}

func startPTY(id string, r *ptyRegistry) (*ptySession, error) {
	cmd := exec.Command("bash", "-l")
	cmd.Dir = defaultCwd
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: ptyDefaultRows, Cols: ptyDefaultCols})
	if err != nil {
		return nil, err
	}
	s := &ptySession{
		id:   id,
		ptmx: ptmx,
		pgid: cmd.Process.Pid,
		ring: newRingBuffer(ptyRingBytes),
		wait: make(chan struct{}),
	}
	go func() {
		cmd.Wait()
		close(s.wait)
	}()
	go s.pump(r)
	return s, nil
}

func (s *ptySession) pump(r *ptyRegistry) {
	buf := make([]byte, ptyReadBufBytes)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			r.broadcast(s, buf[:n])
		}
		if err != nil {
			break
		}
	}
	<-s.wait
	r.finish(s)
}

func (r *ptyRegistry) broadcast(s *ptySession, p []byte) {
	var dead *websocket.Conn
	s.mu.Lock()
	s.ring.Write(p)
	if s.attached != nil {
		if err := writeChunks(s.attached, p); err != nil {
			dead = s.attached
			s.attached = nil
		}
	}
	s.mu.Unlock()
	if dead != nil {
		dead.CloseNow()
	}
}

func (r *ptyRegistry) finish(s *ptySession) {
	r.mu.Lock()
	if r.sessions[s.id] == s {
		delete(r.sessions, s.id)
	}
	s.mu.Lock()
	s.exited = true
	conn := s.attached
	s.attached = nil
	s.mu.Unlock()
	r.mu.Unlock()
	s.ptmx.Close()
	if conn != nil {
		conn.Close(websocket.StatusNormalClosure, "session exited")
	}
}

func (s *ptySession) attach(conn *websocket.Conn) (*websocket.Conn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exited {
		return nil, false
	}
	if buf := s.ring.Bytes(); len(buf) > 0 {
		if err := writeChunks(conn, buf); err != nil {
			return nil, false
		}
	}
	old := s.attached
	s.attached = conn
	return old, true
}

func (s *ptySession) detach(conn *websocket.Conn) {
	s.mu.Lock()
	if s.attached == conn {
		s.attached = nil
	}
	s.mu.Unlock()
}

func writeChunks(conn *websocket.Conn, data []byte) error {
	for len(data) > 0 {
		n := min(len(data), ptyFrameBytes)
		ctx, cancel := context.WithTimeout(context.Background(), ptyWriteTimeout)
		err := conn.Write(ctx, websocket.MessageBinary, data[:n])
		cancel()
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

type ptyControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (d *daemon) pty(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !ptyIDPattern.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, ipc.ErrorResponse{Error: "invalid pty id"})
		return
	}
	s, err := d.ptys.getOrStart(id)
	if err != nil {
		if errors.Is(err, errTooManyPTYs) {
			writeJSON(w, http.StatusTooManyRequests, ipc.ErrorResponse{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, ipc.ErrorResponse{Error: err.Error()})
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	old, ok := s.attach(conn)
	if !ok {
		conn.Close(websocket.StatusInternalError, "attach failed")
		return
	}
	if old != nil {
		go old.Close(websocket.StatusNormalClosure, "replaced")
	}
	defer s.detach(conn)
	for {
		typ, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		switch typ {
		case websocket.MessageBinary:
			if _, err := s.ptmx.Write(data); err != nil {
				return
			}
		case websocket.MessageText:
			var msg ptyControl
			if json.Unmarshal(data, &msg) != nil || msg.Type != "resize" {
				continue
			}
			if msg.Cols < ptyMinDimension || msg.Cols > ptyMaxDimension || msg.Rows < ptyMinDimension || msg.Rows > ptyMaxDimension {
				continue
			}
			_ = pty.Setsize(s.ptmx, &pty.Winsize{Cols: uint16(msg.Cols), Rows: uint16(msg.Rows)})
		}
	}
}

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
	"unsafe"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/coder/websocket"
	"github.com/creack/pty"
)

const (
	ptyRingBytes        = 64 << 10
	ptyFrameBytes       = 16 << 10
	ptyReadLimitBytes   = 128 << 10
	ptyOutQueue         = 64
	maxPTYSessions      = 4
	ptyDefaultCols      = 80
	ptyDefaultRows      = 24
	ptyMinDimension     = 1
	ptyMaxDimension     = 500
	ptyWriteTimeout     = 5 * time.Second
	ptyReadBufBytes     = 32 << 10
	ptyReadPollInterval = 100 * time.Millisecond
	ptyExitDrainTimeout = 250 * time.Millisecond
	ptySelectMaxFD      = 1024
)

var (
	ptyIDPattern   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	errTooManyPTYs = errors.New("too many pty sessions")
)

func defaultPTYDir() string {
	if info, err := os.Stat(defaultCwd); err == nil && info.IsDir() {
		return defaultCwd
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd
	}
	return "."
}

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

type ptyOut struct {
	data []byte
	done bool
}

type ptyAttachment struct {
	conn   *websocket.Conn
	out    chan ptyOut
	stop   chan struct{}
	prefix []byte
	once   sync.Once
}

func (a *ptyAttachment) stopWriter() {
	a.once.Do(func() {
		close(a.stop)
	})
}

type ptySession struct {
	id   string
	ptmx *os.File
	pgid int
	ring *ringBuffer
	wait chan struct{}

	mu       sync.Mutex
	attached *ptyAttachment
	exited   bool
}

type ptyRegistry struct {
	mu       sync.Mutex
	sessions map[string]*ptySession
	pending  map[string]int
	dir      string
	user     *account
}

func newPTYRegistry(dir string) *ptyRegistry {
	return &ptyRegistry{
		sessions: map[string]*ptySession{},
		pending:  map[string]int{},
		dir:      dir,
	}
}

func (r *ptyRegistry) usedSlotsLocked() int {
	n := len(r.sessions)
	for id := range r.pending {
		if _, ok := r.sessions[id]; !ok {
			n++
		}
	}
	return n
}

func (r *ptyRegistry) reserve(id string) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[id]; ok {
		s.mu.Lock()
		exited := s.exited
		s.mu.Unlock()
		if !exited {
			return func() {}, nil
		}
		delete(r.sessions, id)
	}
	if r.pending[id] == 0 && r.usedSlotsLocked() >= maxPTYSessions {
		return nil, errTooManyPTYs
	}
	r.pending[id]++
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.pending[id] <= 1 {
				delete(r.pending, id)
			} else {
				r.pending[id]--
			}
		})
	}, nil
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
	if r.pending[id] == 0 && r.usedSlotsLocked() >= maxPTYSessions {
		return nil, errTooManyPTYs
	}
	s, err := startPTY(id, r.dir, r)
	if err != nil {
		return nil, err
	}
	r.sessions[id] = s
	return s, nil
}

func (r *ptyRegistry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.usedSlotsLocked()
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
	}
}

func startPTY(id, dir string, r *ptyRegistry) (*ptySession, error) {
	cmd := exec.Command("bash", "-l")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	r.user.apply(cmd)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: ptyDefaultRows, Cols: ptyDefaultCols})
	if err != nil {
		return nil, err
	}
	if tty, ok := cmd.Stdin.(*os.File); ok && r.user != nil {
		// So programs can reopen the terminal by name.
		os.Chown(tty.Name(), int(r.user.uid), -1)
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

func fdReadable(fd int, timeout time.Duration) (bool, error) {
	if fd < 0 || fd >= ptySelectMaxFD {
		return false, syscall.EBADF
	}
	var set syscall.FdSet
	wordBits := 8 * int(unsafe.Sizeof(uintptr(0)))
	wordSize := int(unsafe.Sizeof(uintptr(0)))
	words := unsafe.Slice((*uintptr)(unsafe.Pointer(&set.Bits[0])), int(unsafe.Sizeof(set.Bits))/wordSize)
	words[fd/wordBits] |= 1 << (uint(fd) % uint(wordBits))
	tv := syscall.NsecToTimeval(timeout.Nanoseconds())
	n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
	if err != nil {
		if errors.Is(err, syscall.EINTR) {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

func (s *ptySession) pump(r *ptyRegistry) {
	buf := make([]byte, ptyReadBufBytes)
	fd := int(s.ptmx.Fd())
	var drainDeadline time.Time
	for {
		select {
		case <-s.wait:
			if drainDeadline.IsZero() {
				drainDeadline = time.Now().Add(ptyExitDrainTimeout)
			}
		default:
		}
		timeout := ptyReadPollInterval
		if !drainDeadline.IsZero() {
			if time.Until(drainDeadline) <= 0 {
				break
			}
			timeout = 0
		}
		ready, err := fdReadable(fd, timeout)
		if err != nil {
			break
		}
		if !ready {
			if !drainDeadline.IsZero() {
				break
			}
			continue
		}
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
	var dead *ptyAttachment
	s.mu.Lock()
	s.ring.Write(p)
	if a := s.attached; a != nil {
		msg := append([]byte(nil), p...)
		select {
		case a.out <- ptyOut{data: msg}:
		default:
			s.attached = nil
			dead = a
		}
	}
	s.mu.Unlock()
	if dead != nil {
		dead.stopWriter()
		dead.conn.CloseNow()
	}
}

func (r *ptyRegistry) finish(s *ptySession) {
	r.mu.Lock()
	if r.sessions[s.id] == s {
		delete(r.sessions, s.id)
	}
	s.mu.Lock()
	s.exited = true
	a := s.attached
	s.attached = nil
	s.mu.Unlock()
	r.mu.Unlock()
	s.ptmx.Close()
	if a == nil {
		return
	}
	select {
	case a.out <- ptyOut{done: true}:
	default:
		a.stopWriter()
		a.conn.CloseNow()
	}
}

func (s *ptySession) attach(conn *websocket.Conn) (*ptyAttachment, *ptyAttachment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exited {
		return nil, nil, false
	}
	snapshot := append([]byte(nil), s.ring.Bytes()...)
	a := &ptyAttachment{
		conn:   conn,
		out:    make(chan ptyOut, ptyOutQueue),
		stop:   make(chan struct{}),
		prefix: snapshot,
	}
	old := s.attached
	s.attached = a
	return a, old, true
}

func (s *ptySession) detach(a *ptyAttachment) {
	s.mu.Lock()
	if s.attached == a {
		s.attached = nil
	}
	s.mu.Unlock()
}

func (s *ptySession) writeLoop(a *ptyAttachment) {
	defer s.detach(a)
	if len(a.prefix) > 0 {
		if err := writeChunks(a.conn, a.prefix); err != nil {
			a.conn.CloseNow()
			return
		}
	}
	for {
		select {
		case msg := <-a.out:
			if msg.done {
				a.conn.Close(websocket.StatusNormalClosure, "session exited")
				return
			}
			if err := writeChunks(a.conn, msg.data); err != nil {
				a.conn.CloseNow()
				return
			}
		case <-a.stop:
			return
		}
	}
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
	release, err := d.ptys.reserve(id)
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, ipc.ErrorResponse{Error: err.Error()})
		return
	}
	defer release()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(ptyReadLimitBytes)
	s, err := d.ptys.getOrStart(id)
	release()
	if err != nil {
		if errors.Is(err, errTooManyPTYs) {
			conn.Close(websocket.StatusTryAgainLater, err.Error())
		} else {
			conn.Close(websocket.StatusInternalError, err.Error())
		}
		return
	}
	a, old, ok := s.attach(conn)
	if !ok {
		conn.Close(websocket.StatusInternalError, "attach failed")
		return
	}
	if old != nil {
		old.stopWriter()
		go old.conn.Close(websocket.StatusNormalClosure, "replaced")
	}
	go s.writeLoop(a)
	defer func() {
		s.detach(a)
		a.stopWriter()
		conn.CloseNow()
	}()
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

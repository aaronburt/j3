package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/aaronburt/j3/internal/agent"
)

const (
	maxPTYRelays     = 2
	maxPTYInputBytes = 64 << 10
	maxPTYFrameBytes = 1 << 20
	ptyChunkBytes    = 16 << 10
	ptyInputQueue    = 16
	ptyOutputQueue   = 16
	ptyOverflowGrace = time.Second
	ptyDialTimeout   = 10 * time.Second
	ptyWriteTimeout  = 5 * time.Second
)

var ptyIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type ptyMessage struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Data string `json:"data,omitempty"`
}

type ptyOp struct {
	data []byte
	text []byte
}

type ptyFrame struct {
	data    []byte
	failure string
}

type ptyRelay struct {
	id     string
	in     chan ptyOp
	out    chan ptyFrame
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once

	mu       sync.Mutex
	conn     *websocket.Conn
	closed   bool
	abortMsg string
}

func (r *ptyRelay) setConn(conn *websocket.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		conn.CloseNow()
		return false
	}
	r.conn = conn
	return true
}

func (r *ptyRelay) closeConn() {
	r.mu.Lock()
	r.closed = true
	conn := r.conn
	r.conn = nil
	r.mu.Unlock()
	r.cancel()
	if conn != nil {
		conn.CloseNow()
	}
}

func (r *ptyRelay) abort(msg string) {
	r.mu.Lock()
	if r.abortMsg == "" {
		r.abortMsg = msg
	}
	r.mu.Unlock()
	r.closeConn()
}

func (r *ptyRelay) takeAbort() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.abortMsg
}

type ptyHub struct {
	mu     sync.Mutex
	relays map[string]*ptyRelay
	base   context.Context
	dial   func(context.Context, string) (*websocket.Conn, error)
	send   func(any) error
	wg     sync.WaitGroup
}

func newPTYHub(ctx context.Context, dial func(context.Context, string) (*websocket.Conn, error), send func(any) error) *ptyHub {
	return &ptyHub{relays: map[string]*ptyRelay{}, base: ctx, dial: dial, send: send}
}

func (h *ptyHub) fail(format string, args ...any) {
	h.send(agent.Event{Type: "error", Text: fmt.Sprintf(format, args...)})
}

func (h *ptyHub) notifyTerminal(r *ptyRelay, failure string) {
	r.once.Do(func() {
		if failure != "" {
			h.fail("%s", failure)
		}
		h.send(ptyMessage{Type: "pty_exit", ID: r.id})
	})
}

func (h *ptyHub) attach(id string) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	if h.dial == nil {
		h.fail("pty unavailable")
		return
	}
	h.removeRelay(id)
	h.mu.Lock()
	full := len(h.relays) >= maxPTYRelays
	h.mu.Unlock()
	if full {
		h.fail("too many pty sessions on this connection")
		return
	}
	ctx, cancel := context.WithCancel(h.base)
	r := &ptyRelay{
		id:     id,
		in:     make(chan ptyOp, ptyInputQueue),
		out:    make(chan ptyFrame, ptyOutputQueue),
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	h.mu.Lock()
	h.relays[id] = r
	h.mu.Unlock()
	h.wg.Add(1)
	go h.run(r)
}

func (h *ptyHub) run(r *ptyRelay) {
	defer h.wg.Done()
	defer close(r.done)
	defer h.remove(r)
	defer r.closeConn()
	defer r.cancel()
	dialCtx, dialCancel := context.WithTimeout(r.ctx, ptyDialTimeout)
	conn, err := h.dial(dialCtx, r.id)
	dialCancel()
	if err != nil {
		if r.ctx.Err() == nil {
			h.notifyTerminal(r, fmt.Sprintf("pty attach failed: %v", err))
		}
		return
	}
	if !r.setConn(conn) {
		return
	}
	conn.SetReadLimit(maxPTYFrameBytes)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h.forward(r, conn)
	}()
	go func() {
		defer wg.Done()
		h.writeLoop(r)
	}()
loop:
	for {
		select {
		case <-r.ctx.Done():
			break loop
		case op := <-r.in:
			if err := writePTYOp(r, conn, op); err != nil {
				if r.ctx.Err() == nil {
					h.abortRelay(r, fmt.Sprintf("pty %s input failed: %v", r.id, err))
				}
				break loop
			}
		}
	}
	wg.Wait()
}

func writePTYOp(r *ptyRelay, conn *websocket.Conn, op ptyOp) error {
	ctx, cancel := context.WithTimeout(r.ctx, ptyWriteTimeout)
	defer cancel()
	if op.text != nil {
		return conn.Write(ctx, websocket.MessageText, op.text)
	}
	return conn.Write(ctx, websocket.MessageBinary, op.data)
}

func (h *ptyHub) forward(r *ptyRelay, conn *websocket.Conn) {
	defer conn.CloseNow()
	for {
		typ, data, err := conn.Read(r.ctx)
		if err != nil {
			if r.ctx.Err() != nil {
				return
			}
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				h.queueFrame(r, ptyFrame{}, fmt.Sprintf("pty %s output overflow", r.id))
				return
			}
			failure := fmt.Sprintf("pty %s connection lost", r.id)
			if errors.Is(err, websocket.ErrMessageTooBig) {
				failure = fmt.Sprintf("pty %s output exceeded limit", r.id)
			}
			h.queueFrame(r, ptyFrame{failure: failure}, failure)
			return
		}
		if typ != websocket.MessageBinary {
			failure := fmt.Sprintf("pty %s protocol error", r.id)
			h.queueFrame(r, ptyFrame{failure: failure}, failure)
			return
		}
		for off := 0; off < len(data); off += ptyChunkBytes {
			end := min(off+ptyChunkBytes, len(data))
			if !h.queueFrame(r, ptyFrame{data: data[off:end]}, fmt.Sprintf("pty %s output overflow", r.id)) {
				return
			}
		}
	}
}

func (h *ptyHub) enqueue(r *ptyRelay, f ptyFrame) bool {
	select {
	case <-r.ctx.Done():
		return false
	case r.out <- f:
		return true
	default:
	}
	timer := time.NewTimer(ptyOverflowGrace)
	defer timer.Stop()
	select {
	case <-r.ctx.Done():
		return false
	case r.out <- f:
		return true
	case <-timer.C:
		return false
	}
}

func (h *ptyHub) queueFrame(r *ptyRelay, f ptyFrame, overflow string) bool {
	if h.enqueue(r, f) {
		return true
	}
	if r.ctx.Err() == nil {
		h.abortRelay(r, overflow)
	}
	return false
}

func (h *ptyHub) writeLoop(r *ptyRelay) {
	for {
		select {
		case f := <-r.out:
			if r.ctx.Err() != nil {
				continue
			}
			if f.data != nil {
				if err := h.send(ptyMessage{Type: "pty_output", ID: r.id, Data: base64.StdEncoding.EncodeToString(f.data)}); err != nil {
					r.closeConn()
					return
				}
				continue
			}
			r.closeConn()
			h.notifyTerminal(r, f.failure)
			return
		case <-r.ctx.Done():
			if msg := r.takeAbort(); msg != "" {
				h.notifyTerminal(r, msg)
			}
			return
		}
	}
}

func (h *ptyHub) remove(r *ptyRelay) {
	h.mu.Lock()
	if h.relays[r.id] == r {
		delete(h.relays, r.id)
	}
	h.mu.Unlock()
}

func (h *ptyHub) removeRelay(id string) *ptyRelay {
	h.mu.Lock()
	r := h.relays[id]
	delete(h.relays, id)
	h.mu.Unlock()
	if r != nil {
		r.closeConn()
	}
	return r
}

func (h *ptyHub) abortRelay(r *ptyRelay, msg string) {
	h.mu.Lock()
	if h.relays[r.id] == r {
		delete(h.relays, r.id)
	}
	h.mu.Unlock()
	r.abort(msg)
}

func (h *ptyHub) lookup(id string) *ptyRelay {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.relays[id]
}

func (h *ptyHub) enqueueOp(r *ptyRelay, op ptyOp, overflow string) {
	select {
	case r.in <- op:
		return
	default:
	}
	if r.ctx.Err() == nil {
		h.abortRelay(r, overflow)
	}
}

func (h *ptyHub) input(id, data string) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	r := h.lookup(id)
	if r == nil || r.ctx.Err() != nil {
		h.fail("pty not attached")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		h.fail("invalid pty input")
		return
	}
	if len(raw) > maxPTYInputBytes {
		h.fail("pty input too large")
		return
	}
	h.enqueueOp(r, ptyOp{data: raw}, fmt.Sprintf("pty %s input queue overflow", id))
}

func (h *ptyHub) resize(id string, cols, rows int) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	r := h.lookup(id)
	if r == nil || r.ctx.Err() != nil {
		h.fail("pty not attached")
		return
	}
	if cols < 1 || cols > 500 || rows < 1 || rows > 500 {
		h.fail("invalid pty size")
		return
	}
	payload, err := json.Marshal(struct {
		Type string `json:"type"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}{Type: "resize", Cols: cols, Rows: rows})
	if err != nil {
		h.fail("pty resize failed")
		return
	}
	h.enqueueOp(r, ptyOp{text: payload}, fmt.Sprintf("pty %s control queue overflow", id))
}

func (h *ptyHub) detach(id string) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	if r := h.removeRelay(id); r != nil {
		<-r.done
	}
}

func (h *ptyHub) closeAll() {
	h.mu.Lock()
	relays := make([]*ptyRelay, 0, len(h.relays))
	for _, r := range h.relays {
		relays = append(relays, r)
	}
	h.relays = map[string]*ptyRelay{}
	h.mu.Unlock()
	for _, r := range relays {
		r.closeConn()
	}
	h.wg.Wait()
}

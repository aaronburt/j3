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
	ptyDialTimeout   = 10 * time.Second
	ptyWriteTimeout  = 5 * time.Second
)

var ptyIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type ptyMessage struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Data string `json:"data,omitempty"`
}

type ptyRelay struct {
	id     string
	conn   *websocket.Conn
	cancel context.CancelFunc
	done   chan struct{}
}

type ptyHub struct {
	mu     sync.Mutex
	relays map[string]*ptyRelay
	base   context.Context
	dial   func(context.Context, string) (*websocket.Conn, error)
	send   func(any)
}

func newPTYHub(ctx context.Context, dial func(context.Context, string) (*websocket.Conn, error), send func(any)) *ptyHub {
	return &ptyHub{relays: map[string]*ptyRelay{}, base: ctx, dial: dial, send: send}
}

func (h *ptyHub) fail(format string, args ...any) {
	h.send(agent.Event{Type: "error", Text: fmt.Sprintf(format, args...)})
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
	h.stop(id)
	h.mu.Lock()
	full := len(h.relays) >= maxPTYRelays
	h.mu.Unlock()
	if full {
		h.fail("too many pty sessions on this connection")
		return
	}
	ctx, cancel := context.WithCancel(h.base)
	dialCtx, dialCancel := context.WithTimeout(ctx, ptyDialTimeout)
	conn, err := h.dial(dialCtx, id)
	dialCancel()
	if err != nil {
		cancel()
		h.fail("pty attach failed: %v", err)
		return
	}
	conn.SetReadLimit(maxPTYFrameBytes)
	r := &ptyRelay{id: id, conn: conn, cancel: cancel, done: make(chan struct{})}
	h.mu.Lock()
	h.relays[id] = r
	h.mu.Unlock()
	go h.pump(ctx, r)
}

func (h *ptyHub) pump(ctx context.Context, r *ptyRelay) {
	defer close(r.done)
	defer h.remove(r)
	defer r.cancel()
	var failure string
	for {
		typ, data, err := r.conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				r.conn.CloseNow()
				h.send(ptyMessage{Type: "pty_exit", ID: r.id})
				return
			}
			if errors.Is(err, websocket.ErrMessageTooBig) {
				failure = fmt.Sprintf("pty %s output exceeded limit", r.id)
			} else {
				failure = fmt.Sprintf("pty %s connection lost", r.id)
			}
			break
		}
		if typ != websocket.MessageBinary {
			failure = fmt.Sprintf("pty %s protocol error", r.id)
			break
		}
		h.send(ptyMessage{Type: "pty_output", ID: r.id, Data: base64.StdEncoding.EncodeToString(data)})
	}
	stopped := ctx.Err() != nil
	r.cancel()
	r.conn.CloseNow()
	if stopped {
		return
	}
	h.fail("%s", failure)
	h.send(ptyMessage{Type: "pty_exit", ID: r.id})
}

func (h *ptyHub) remove(r *ptyRelay) {
	h.mu.Lock()
	if h.relays[r.id] == r {
		delete(h.relays, r.id)
	}
	h.mu.Unlock()
}

func (h *ptyHub) lookup(id string) *ptyRelay {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.relays[id]
}

func (h *ptyHub) input(id, data string) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	r := h.lookup(id)
	if r == nil {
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
	ctx, cancel := context.WithTimeout(h.base, ptyWriteTimeout)
	defer cancel()
	if err := r.conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		h.fail("pty input failed: %v", err)
	}
}

func (h *ptyHub) resize(id string, cols, rows int) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	r := h.lookup(id)
	if r == nil {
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
	ctx, cancel := context.WithTimeout(h.base, ptyWriteTimeout)
	defer cancel()
	if err := r.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		h.fail("pty resize failed: %v", err)
	}
}

func (h *ptyHub) detach(id string) {
	if !ptyIDPattern.MatchString(id) {
		h.fail("invalid pty id")
		return
	}
	h.stop(id)
}

func (h *ptyHub) stop(id string) {
	h.mu.Lock()
	r := h.relays[id]
	delete(h.relays, id)
	h.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	r.conn.CloseNow()
	<-r.done
}

func (h *ptyHub) closeAll() {
	h.mu.Lock()
	ids := make([]string, 0, len(h.relays))
	for id := range h.relays {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	for _, id := range ids {
		h.stop(id)
	}
}

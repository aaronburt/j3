package server

import (
	"sync"

	"github.com/aaronburt/j3/internal/agent"
)

type Hub struct {
	mu   sync.Mutex
	subs map[chan agent.Event]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[chan agent.Event]struct{}{}}
}

func (h *Hub) Subscribe() (<-chan agent.Event, func()) {
	ch := make(chan agent.Event, 256)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan agent.Event]struct{}{}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			close(ch)
			h.mu.Unlock()
		})
	}
}

func (h *Hub) Publish(e agent.Event) {
	h.PublishExcept(nil, e)
}

// PublishExcept delivers e to every subscriber except the one that owns skip.
// Sockets use it to fan a turn's events out to the user's other devices while
// they write the same events straight to the originating connection.
func (h *Hub) PublishExcept(skip <-chan agent.Event, e agent.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		if skip != nil && (<-chan agent.Event)(ch) == skip {
			continue
		}
		select {
		case ch <- e:
		default:
		}
	}
}

// Listeners counts the connected subscribers.
func (h *Hub) Listeners() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

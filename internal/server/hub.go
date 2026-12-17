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
	ch := make(chan agent.Event, 16)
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
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

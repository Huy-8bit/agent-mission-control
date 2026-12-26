// Package live distributes committed events to subscribers in this process.
package live

import (
	"encoding/json"
	"sync"

	"github.com/google/uuid"
)

// Item is one committed event, already encoded for the stream.
type Item struct {
	Seq       int64
	Workspace uuid.UUID
	JSON      json.RawMessage
}

// Message carries events in commit order, or the kinds of projections that changed.
type Message struct {
	Items []Item
	Kinds []string
}

type Subscriber struct {
	C      chan Message
	closed bool
}

type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
	keys map[string]chan struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[*Subscriber]struct{}{}, keys: map[string]chan struct{}{}}
}

func (h *Hub) Subscribe(buffer int) *Subscriber {
	s := &Subscriber{C: make(chan Message, buffer)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *Hub) Unsubscribe(s *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(s)
}

func (h *Hub) remove(s *Subscriber) {
	if !s.closed {
		s.closed = true
		delete(h.subs, s)
		close(s.C)
	}
}

// Publish never blocks. A subscriber whose buffer is full is closed; it must resync.
func (h *Hub) Publish(m Message) {
	if len(m.Items) == 0 && len(m.Kinds) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		select {
		case s.C <- m:
		default:
			h.remove(s)
		}
	}
}

func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Wait returns a channel that is closed at the next Wake of the key. Take the channel
// before reading the state it guards, so that no wake-up is lost.
func (h *Hub) Wait(key string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.keys[key]
	if !ok {
		c = make(chan struct{})
		h.keys[key] = c
	}
	return c
}

func (h *Hub) Wake(keys ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range keys {
		if c, ok := h.keys[k]; ok {
			close(c)
			delete(h.keys, k)
		}
	}
}

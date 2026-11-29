// hub.go holds Message.

package server

import (
	"sync"

	"github.com/wow-look-at-my/go-containers/set"
)

// Message is one item on the event stream. Name is the SSE event name.
type Message struct {
	Name string
	Data any
}

// subscriberBuffer is how many messages a slow client may fall behind before the hub drops it.
const subscriberBuffer = 256

// Hub fans messages out to every connected client.
type Hub struct {
	mu   sync.Mutex
	subs set.Set[chan Message]
}

// NewHub makes an empty hub.
func NewHub() *Hub { return &Hub{subs: set.New[chan Message]()} }

// Subscribe adds a client. The channel closes when the hub drops it.
func (h *Hub) Subscribe() chan Message {
	ch := make(chan Message, subscriberBuffer)
	h.mu.Lock()
	h.subs.Add(ch)
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes a client.
func (h *Hub) Unsubscribe(ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs.Contains(ch) {
		h.subs.Remove(ch)
		close(ch)
	}
}

// Publish sends m to every client without blocking.
func (h *Hub) Publish(m Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var drop []chan Message
	for ch := range h.subs.All() {
		select {
		case ch <- m:
		default:
			drop = append(drop, ch)
		}
	}
	for _, ch := range drop {
		h.subs.Remove(ch)
		close(ch)
	}
}

// Count returns the number of connected clients.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.subs.Len()
}

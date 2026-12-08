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

// EventRestart is the last event of a daemon that restarts in place.
const EventRestart = "restart"

// subscriberBuffer is how many messages a slow client may fall behind before the hub drops it.
const subscriberBuffer = 256

// Hub fans messages out to every connected client.
type Hub struct {
	mu   sync.Mutex
	subs set.Set[chan Message]
	// last is the message of Close. A hub with one takes no new clients.
	last *Message
}

// NewHub makes an empty hub.
func NewHub() *Hub { return &Hub{subs: set.New[chan Message]()} }

// Subscribe adds a client. The channel closes when the hub drops it. A
// closed hub gives a channel that holds only the last message.
func (h *Hub) Subscribe() chan Message {
	ch := make(chan Message, subscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last != nil {
		ch <- *h.last
		close(ch)
		return ch
	}
	h.subs.Add(ch)
	return ch
}

// Close sends last to every client, then closes every channel. Each event
// stream then ends after it writes last.
func (h *Hub) Close(last Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = &last
	for ch := range h.subs.All() {
		select {
		case ch <- last:
		default:
		}
		close(ch)
	}
	h.subs = set.New[chan Message]()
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

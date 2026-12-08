package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHubDropsSlowClient(t *testing.T) {
	h := NewHub()
	fast := h.Subscribe()
	slow := h.Subscribe()
	assert.Equal(t, 2, h.Count())
	for i := range subscriberBuffer {
		h.Publish(Message{Name: "x", Data: i})
		<-fast
	}
	h.Publish(Message{Name: "x"})
	assert.Equal(t, 1, h.Count(), "the client that fell behind is dropped")
	n := 0
	for range slow {
		n++
	}
	assert.Equal(t, subscriberBuffer, n, "its channel closes after the buffered messages")
	h.Unsubscribe(slow)
	h.Unsubscribe(fast)
	assert.Equal(t, 0, h.Count())
	n = 0
	for range fast {
		n++
	}
	assert.Equal(t, 1, n, "the fast client got the last message, then its channel closed")
}

func drain(ch chan Message) []string {
	var names []string
	for m := range ch {
		names = append(names, m.Name)
	}
	return names
}

func TestHubCloseEndsEveryStreamWithTheLastMessage(t *testing.T) {
	h := NewHub()
	before := h.Subscribe()
	h.Publish(Message{Name: "update"})
	h.Close(Message{Name: "restart"})
	assert.Equal(t, []string{"update", "restart"}, drain(before))
	assert.Equal(t, 0, h.Count())

	after := h.Subscribe()
	assert.Equal(t, []string{"restart"}, drain(after), "a client that comes after Close gets only the last message")
	assert.Equal(t, 0, h.Count())
	h.Publish(Message{Name: "update"})
	h.Unsubscribe(after)
}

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
	_, open := <-fast
	assert.False(t, open)
}

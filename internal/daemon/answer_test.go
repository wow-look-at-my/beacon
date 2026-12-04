package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
)

func TestAnswerOverTheAPI(t *testing.T) {
	f := start(t, "")
	ctx := context.Background()
	c := f.local(t)
	remote, err := client.New("http://"+f.addr, f.token)
	require.NoError(t, err)

	var mu sync.Mutex
	var resolved []alert.Alert
	evCtx, evCancel := context.WithCancel(ctx)
	defer evCancel()
	// The snapshot says the stream is open. An event before that is lost.
	open := make(chan struct{})
	go c.Events(evCtx, func(name string, data []byte) {
		if name == "snapshot" {
			close(open)
			return
		}
		var ev alert.Event
		if name != string(alert.EvResolve) || json.Unmarshal(data, &ev) != nil {
			return
		}
		mu.Lock()
		resolved = append(resolved, ev.Alert)
		mu.Unlock()
	})
	select {
	case <-open:
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream did not open")
	}

	a, err := c.Emit(ctx, alert.EmitSpec{Key: "q", Title: "allow it?", Severity: alert.Page, Choices: []string{"Allow", "Deny"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"Allow", "Deny"}, a.Choices)

	_, err = remote.Answer(ctx, "q", "Maybe")
	var ce *client.Error
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusBadRequest, ce.Status)

	a, err = remote.Answer(ctx, "q", "Allow")
	require.NoError(t, err)
	assert.Equal(t, alert.Resolved, a.State)
	assert.Equal(t, "Allow", a.Answer)

	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(resolved) == 1 }, 5*time.Second, 10*time.Millisecond)
	mu.Lock()
	assert.Equal(t, "Allow", resolved[0].Answer, "an answer on one machine reaches a stream on another")
	mu.Unlock()

	_, err = remote.Answer(ctx, "no-such-alert", "Allow")
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusNotFound, ce.Status)
}

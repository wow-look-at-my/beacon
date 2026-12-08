package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/server"
)

// TestEventsReplaceAnAttemptThatHangs serves a restart, then a connection
// that never answers, then the new daemon. Events must reach the new daemon
// and not return.
func TestEventsReplaceAnAttemptThatHangs(t *testing.T) {
	var n atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			fmt.Fprintf(w, "event: snapshot\ndata: {}\n\nevent: %s\ndata: null\n\n", server.EventRestart)
		case 2:
			select {
			case <-release:
			case <-r.Context().Done():
			}
		default:
			fmt.Fprint(w, "event: snapshot\ndata: {}\n\nevent: update\ndata: {}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	defer close(release)

	c, err := New(srv.URL, "secret")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	names := make(chan string, 16)
	ended := make(chan error, 1)
	go func() { ended <- c.Events(ctx, func(name string, _ []byte) { names <- name }) }()

	var got []string
	timeout := time.After(restartAnswer + 10*time.Second)
	for len(got) < 3 {
		select {
		case name := <-names:
			got = append(got, name)
		case err := <-ended:
			require.FailNow(t, "Events returned", "%v", err)
		case <-timeout:
			require.FailNow(t, "the stream did not reach the new daemon", "got %v", got)
		}
	}
	assert.Equal(t, []string{"snapshot", "snapshot", "update"}, got, "the restart event itself does not reach the caller")
	assert.Equal(t, int32(3), n.Load())
}

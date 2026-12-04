package tray

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestTraySendsChangesOfAShownAlertToTheNotifier(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "build", Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Total: 40}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)

	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "build", Progress: &alert.Progress{Done: 20, Total: 40}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(r.n.updates()) == 1 }, 5*time.Second, 10*time.Millisecond, "the bar on the screen moves")
	assert.Equal(t, alert.Progress{Done: 20, Total: 40}, *r.n.updates()[0].Progress)
	s, _ := r.n.counts()
	assert.Equal(t, 1, s, "a change is no second pop")

	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "quiet", Title: "Indexing", Severity: alert.Badge, Progress: &alert.Progress{Total: 4}})
	require.NoError(t, err)
	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "quiet", Progress: &alert.Progress{Done: 2, Total: 4}})
	require.NoError(t, err)
	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "build", Resolve: true})
	require.NoError(t, err)
	require.Eventually(t, func() bool { _, n := r.n.counts(); return n == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Len(t, r.n.updates(), 1, "an alert that never popped gets no update")
}

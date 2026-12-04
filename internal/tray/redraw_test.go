package tray

import (
	"context"
	"strings"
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

func TestStays(t *testing.T) {
	popped := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	work := &alert.Progress{Total: 4}
	assert.True(t, stays(alert.Alert{Severity: alert.Page}))
	assert.True(t, stays(alert.Alert{Severity: alert.Banner, NotifiedAt: popped, Progress: work}))
	assert.True(t, stays(alert.Alert{Severity: alert.Banner, NotifiedAt: popped, Choices: []string{"Yes"}}))
	assert.False(t, stays(alert.Alert{Severity: alert.Banner, NotifiedAt: popped}), "a plain banner goes away by itself")
	assert.False(t, stays(alert.Alert{Severity: alert.Banner, Progress: work}), "the daemon held this pop back")
	assert.False(t, stays(alert.Alert{Severity: alert.Badge, NotifiedAt: popped, Progress: work}))
}

func TestTrayReconnectBringsBackWorkThatRuns(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "build", Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Total: 40}})
	require.NoError(t, err)
	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "note", Title: "saved", Severity: alert.Banner})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 2 }, 5*time.Second, 10*time.Millisecond)

	r.stopD()
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "cannot reach") }, 5*time.Second, 10*time.Millisecond)
	r.tray.mu.Lock()
	r.tray.shown = map[string]bool{}
	r.tray.mu.Unlock()
	r.stopD = startDaemon(t, r.dir, r.sock)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 3 }, 10*time.Second, 20*time.Millisecond, "the card of work that runs comes back")
	time.Sleep(200 * time.Millisecond)
	s, _ := r.n.counts()
	assert.Equal(t, 3, s, "a plain banner does not pop again")
}

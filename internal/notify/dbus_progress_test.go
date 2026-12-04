package notify

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestDBusSendsProgressAsTheValueHint(t *testing.T) {
	privateBus(t)
	srv := startServer(t, "actions")
<<<<<<< HEAD
	n, err := New(KindSystem)
=======
<<<<<<< HEAD
	n, err := New(KindSystem)
=======
	n, err := New()
>>>>>>> origin/master
>>>>>>> 9bf7c742b5ebd21a833a2bae40201aa2f1d77011
	require.NoError(t, err)
	defer n.Close()

	item := alert.Alert{ID: "emit/event/build", Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Done: 12, Total: 40}}
	require.NoError(t, n.Show(item))
	item.Progress = &alert.Progress{}
	require.NoError(t, n.Show(item))
	srv.mu.Lock()
	defer srv.mu.Unlock()
	require.Len(t, srv.calls, 2)
	assert.Equal(t, int32(30), srv.calls[0].hints["value"].Value())
	assert.NotContains(t, srv.calls[1].hints, "value", "work with no known end has no value")
}

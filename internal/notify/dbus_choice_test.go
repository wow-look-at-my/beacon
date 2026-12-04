package notify

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestDBusShowsChoicesInPlaceOfAck(t *testing.T) {
	privateBus(t)
	srv := startServer(t, "actions")
	n, err := New(KindSystem)
	require.NoError(t, err)
	defer n.Close()

	q := alert.Alert{ID: "emit/event/q", Title: "allow it?", Severity: alert.Page, Choices: []string{"Allow", "Deny"}}
	require.NoError(t, n.Show(q))
	srv.mu.Lock()
	require.Len(t, srv.calls, 1)
	actions := srv.calls[0].actions
	srv.mu.Unlock()
	assert.Equal(t, []string{ActionDefault, "Open", ChoicePrefix + "Allow", "Allow", ChoicePrefix + "Deny", "Deny"}, actions)

	require.NoError(t, srv.emit("ActionInvoked", uint32(1), ChoicePrefix+"Deny"))
	select {
	case a := <-n.Actions():
		assert.Equal(t, Action{AlertID: "emit/event/q", Name: ChoicePrefix + "Deny"}, a)
	case <-time.After(5 * time.Second):
		t.Fatal("no action arrived")
	}
}

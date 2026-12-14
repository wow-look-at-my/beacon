package notify

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestTheShowTimeSetsTheCardTime(t *testing.T) {
	assert.Equal(t, 5*time.Second, cardTime(alert.Alert{Title: "saved", Severity: alert.Banner, Show: 5 * time.Second}))
	assert.Equal(t, 3*time.Second, cardTime(alert.Alert{Title: "disk", Severity: alert.Page, Show: 3 * time.Second}), "a show time wins over the rule of a page")
	assert.Equal(t, time.Second, cardTime(alert.Alert{Title: "q", Severity: alert.Banner, Choices: []string{"Yes"}, Show: time.Second}))
	assert.Equal(t, BannerTime, cardTime(alert.Alert{Title: "saved", Severity: alert.Banner}))
}

func TestOwnCardsTimeThemselves(t *testing.T) {
	var n Notifier = &ownNotifier{}
	s, ok := n.(SelfTimer)
	require.True(t, ok)
	assert.True(t, s.SelfTimed(alert.Alert{Show: time.Second}))
	assert.False(t, s.SelfTimed(alert.Alert{}), "with no show time the tray takes the card down")
}

func TestDBusSendsTheShowTimeAsTheTimeout(t *testing.T) {
	privateBus(t)
	srv := startServer(t, "actions")
	n, err := New(KindSystem)
	require.NoError(t, err)
	defer n.Close()
	_, ok := n.(SelfTimer)
	assert.False(t, ok, "a D-Bus server keeps its own time; the tray retracts")

	require.NoError(t, n.Show(alert.Alert{ID: "a", Title: "saved", Severity: alert.Banner, Show: 5 * time.Second}))
	require.NoError(t, n.Show(alert.Alert{ID: "b", Title: "disk", Severity: alert.Page, Show: 1500 * time.Millisecond}))
	require.NoError(t, n.Show(alert.Alert{ID: "c", Title: "long", Severity: alert.Banner, Show: 1000 * time.Hour}))
	srv.mu.Lock()
	defer srv.mu.Unlock()
	require.Len(t, srv.calls, 3)
	assert.Equal(t, int32(5000), srv.calls[0].timeout)
	assert.Equal(t, int32(1500), srv.calls[1].timeout, "a page with a show time goes after it")
	assert.Equal(t, int32(math.MaxInt32), srv.calls[2].timeout, "a long show time is cut to what D-Bus holds")
}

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

func TestBarAndTaskLabel(t *testing.T) {
	assert.Equal(t, "▰▰▰▱▱▱▱▱▱▱ 30%", bar(alert.Progress{Done: 3, Total: 10}))
	assert.Equal(t, "▰▰▰▰▰▰▰▰▰▰ 100%", bar(alert.Progress{Done: 4, Total: 4}))
	assert.Equal(t, "⏳", bar(alert.Progress{}))

	one := []alert.Alert{{Progress: &alert.Progress{Done: 42, Total: 100}}}
	assert.Equal(t, "42", taskLabel(one))
	one[0].Progress = &alert.Progress{Done: 4, Total: 4}
	assert.Empty(t, taskLabel(one), "the icon font has no room for three digits")
	one[0].Progress = &alert.Progress{}
	assert.Empty(t, taskLabel(one))
	assert.Empty(t, taskLabel(append(one, one[0])), "several items have no single percent")

	v := view{connected: true, tasks: one}
	assert.Equal(t, IconSpec{Fill: colorBadge, Ring: true}, v.icon())
	assert.Equal(t, "1 in progress", v.summary())
	v.firing, v.top = 1, alert.Page
	assert.Equal(t, colorPage, v.icon().Fill, "an alert outranks work that runs")
	assert.Equal(t, "1 firing · 1 in progress", v.summary())
}

func TestTrayShowsWorkApartFromAlerts(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "build", Title: "Building the app", Severity: alert.Badge, Progress: &alert.Progress{Total: 40}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "1 in progress") }, 5*time.Second, 10*time.Millisecond)
	assert.NotContains(t, r.ui.tip(), "firing", "work that runs is not an alert")
	require.NotNil(t, r.ui.find("▱▱▱▱▱▱▱▱▱▱ 0%  Building the app"))
	assert.Nil(t, r.ui.find("Ack"), "there is nothing to ack")

	_, err = r.c.Emit(ctx, alert.EmitSpec{Key: "build", Progress: &alert.Progress{Done: 20, Total: 40}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return r.ui.find("▰▰▰▰▰▱▱▱▱▱ 50%  Building the app") != nil }, 5*time.Second, 10*time.Millisecond, "the bar moves in place")
	require.NotNil(t, r.ui.find("20/40 (50%)"))
	s, _ := r.n.counts()
	assert.Equal(t, 0, s, "a badge item never pops")

	r.ui.find("Dismiss").OnClick()
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "All clear") }, 5*time.Second, 10*time.Millisecond)
	assert.Nil(t, r.ui.find("Building the app"))
}

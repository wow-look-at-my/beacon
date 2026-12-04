package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestProgressTicksUpdateTheRowAndSkipHistory(t *testing.T) {
	s, _ := open(t)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := alert.New(func(ev alert.Event) { require.NoError(t, s.Apply(ev)) }, nil)
	_, err := e.Emit(alert.EmitSpec{Key: "build", Title: "Building", Severity: alert.Badge, Progress: &alert.Progress{Total: 40}}, t0)
	require.NoError(t, err)
	before, err := s.History("build", 100)
	require.NoError(t, err)

	for done := int64(1); done <= 30; done++ {
		_, err = e.Emit(alert.EmitSpec{Key: "build", Progress: &alert.Progress{Done: done, Total: 40}}, t0.Add(time.Duration(done)*time.Second))
		require.NoError(t, err)
	}
	after, err := s.History("build", 100)
	require.NoError(t, err)
	assert.Len(t, after, len(before), "a tick writes no history row")

	got, err := s.Alerts()
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, alert.Progress{Done: 30, Total: 40}, *got[0].Progress, "a restart shows the latest value")
}

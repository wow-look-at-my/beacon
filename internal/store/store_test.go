package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
)

func open(t *testing.T) (*Store, string) {
	p := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(p)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s, p
}

func TestApplyAndReload(t *testing.T) {
	s, p := open(t)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := alert.New(func(ev alert.Event) { require.NoError(t, s.Apply(ev)) }, nil)
	e.ObserveCheck("ci", []alert.RuleResult{{Rule: alert.Rule{Name: "r", Severity: alert.Page}, Instances: []alert.Instance{{Key: "a", Title: "A"}, {Key: "b", Title: "B"}}}}, t0)
	_, err := e.Ack("ci/r/a", t0.Add(time.Minute))
	require.NoError(t, err)
	_, err = e.Emit(alert.EmitSpec{Key: "x", Title: "pushed", Severity: alert.Badge}, t0)
	require.NoError(t, err)
	_, err = e.Resolve("emit/event/x", t0)
	require.NoError(t, err)
	e.Tick(t0.Add(48 * time.Hour))
	require.NoError(t, s.Close())

	s2, err := Open(p)
	require.NoError(t, err)
	defer s2.Close()
	got, err := s2.Alerts()
	require.NoError(t, err)
	byID := map[string]alert.Alert{}
	for _, a := range got {
		byID[a.ID] = a
	}
	require.Len(t, byID, 2, "the removed alert leaves the table")
	assert.Equal(t, alert.Acked, byID["ci/r/a"].State)
	assert.Equal(t, alert.Firing, byID["ci/r/b"].State)
	assert.False(t, byID["ci/r/b"].NotifiedAt.IsZero(), "the pop is recorded, so a restart does not pop again")

	all, err := s2.History("", 100)
	require.NoError(t, err)
	assert.Equal(t, alert.EvRemove, all[0].Kind, "newest first")
	one, err := s2.History("ci/r/a", 100)
	require.NoError(t, err)
	assert.Equal(t, "acked", one[0].Note)
	for _, ev := range one {
		assert.Equal(t, "ci/r/a", ev.Alert.ID)
	}
	lim, err := s2.History("", 2)
	require.NoError(t, err)
	assert.Len(t, lim, 2)
}

func TestTimes(t *testing.T) {
	s, _ := open(t)
	got, err := s.Time("pause")
	require.NoError(t, err)
	assert.True(t, got.IsZero())
	t1 := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	require.NoError(t, s.SetTime("pause", t1))
	require.NoError(t, s.SetTime("pause", t1.Add(time.Hour)))
	got, err = s.Time("pause")
	require.NoError(t, err)
	assert.True(t, got.Equal(t1.Add(time.Hour)))
	require.NoError(t, s.SetTime("pause", time.Time{}))
	got, err = s.Time("pause")
	require.NoError(t, err)
	assert.True(t, got.IsZero())
}

func TestOpenBadPath(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "missing", "dir", "x.db"))
	require.Error(t, err)
}

func TestClosedErrors(t *testing.T) {
	s, _ := open(t)
	require.NoError(t, s.Close())
	_, err := s.Alerts()
	require.Error(t, err)
	_, err = s.History("", 1)
	require.Error(t, err)
	require.Error(t, s.Apply(alert.Event{Kind: alert.EvUpdate}))
	require.Error(t, s.SetTime("k", time.Now()))
	_, err = s.Time("k")
	require.Error(t, err)
}

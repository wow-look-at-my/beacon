package alert

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmitKeepsTheShowTime(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	a, err := e.Emit(EmitSpec{Key: "saved", Title: "saved", Severity: Banner, Show: 5 * time.Second}, t0)
	require.NoError(t, err)
	assert.Equal(t, 5*time.Second, a.Show)
	assert.Equal(t, 5*time.Second, e.Snapshot()[0].Show)

	n := len(r.events)
	_, err = e.Emit(EmitSpec{Key: "saved", Title: "saved", Severity: Banner, Show: 5 * time.Second}, t0)
	require.NoError(t, err)
	assert.Len(t, r.events, n, "the same show time is no change")

	a, err = e.Emit(EmitSpec{Key: "saved", Title: "saved", Severity: Banner, Show: 2 * time.Second}, t0)
	require.NoError(t, err)
	assert.Equal(t, 2*time.Second, a.Show)
	require.Len(t, r.events, n+1)
	assert.Equal(t, EvUpdate, r.events[n].Kind)
	assert.Equal(t, "changed", r.events[n].Note, "a new show time is a change")

	a, err = e.Emit(EmitSpec{Key: "saved", Title: "saved", Severity: Banner}, t0)
	require.NoError(t, err)
	assert.Zero(t, a.Show, "an emit with no show time clears it")
}

func TestEmitRejectsANegativeShowTime(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Banner, Show: -time.Second}, t0)
	require.EqualError(t, err, "emit: show is negative")
	assert.Empty(t, e.Snapshot(), "a rejected emit makes no alert")
}

func TestShowTimeInJSON(t *testing.T) {
	b, err := json.Marshal(Alert{ID: "x", Show: 5 * time.Second})
	require.NoError(t, err)
	assert.Contains(t, string(b), `"show":5000000000`)
	b, err = json.Marshal(Alert{ID: "x"})
	require.NoError(t, err)
	assert.NotContains(t, string(b), `"show"`)
}

func TestAnExpiredAlertCarriesTheExpiredNote(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	_, err := e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Banner, TTL: time.Second, Show: time.Second}, t0)
	require.NoError(t, err)
	e.Tick(t0.Add(time.Second))
	last := r.events[len(r.events)-1]
	assert.Equal(t, EvResolve, last.Kind)
	assert.Equal(t, NoteExpired, last.Note)
	assert.Equal(t, time.Second, last.Alert.Show)
}

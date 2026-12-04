package alert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func working(done, total int64) []RuleResult {
	return []RuleResult{{rule(Badge, 0, 0), []Instance{{Key: "a", Title: "t", Progress: &Progress{Done: done, Total: total}}}}}
}

func TestCheckInstanceCarriesProgress(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("job", working(1, 4), t0)
	snap := e.Snapshot()
	require.Len(t, snap, 1)
	assert.Equal(t, Firing, snap[0].State)
	assert.Equal(t, Progress{Done: 1, Total: 4}, *snap[0].Progress)
	assert.Equal(t, Progress{Done: 1, Total: 4}, *r.events[0].Alert.Progress, "the first event carries the progress")

	e.ObserveCheck("job", working(2, 4), t0.Add(time.Second))
	last := r.events[len(r.events)-1]
	assert.Equal(t, EvUpdate, last.Kind)
	assert.Equal(t, NoteProgress, last.Note)
	assert.Equal(t, Progress{Done: 2, Total: 4}, *last.Alert.Progress)

	before := len(r.events)
	e.ObserveCheck("job", working(2, 4), t0.Add(2*time.Second))
	assert.Len(t, r.events, before, "the same value sends nothing")

	e.ObserveCheck("job", []RuleResult{{rule(Badge, 0, 0), nil}}, t0.Add(3*time.Second))
	assert.Equal(t, Resolved, e.Snapshot()[0].State)
}

func TestCheckInstanceWithNoProgressKeepsThePushedOne(t *testing.T) {
	e := New(nil, nil)
	e.ObserveCheck("job", []RuleResult{{rule(Badge, 0, 0), inst("a")}}, t0)
	_, err := e.Emit(EmitSpec{Source: "job", Rule: "r", Key: "a", Progress: &Progress{Done: 3, Total: 9}}, t0)
	require.NoError(t, err)
	e.ObserveCheck("job", []RuleResult{{rule(Badge, 0, 0), inst("a")}}, t0.Add(time.Second))
	assert.Equal(t, Progress{Done: 3, Total: 9}, *e.Snapshot()[0].Progress)
}

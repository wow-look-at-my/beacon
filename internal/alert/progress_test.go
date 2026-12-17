package alert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProgress(t *testing.T) {
	for in, want := range map[string]Progress{
		"":      {},
		"40%":   {Done: 40, Total: 100},
		"40":    {Done: 40, Total: 100},
		"3/10":  {Done: 3, Total: 10},
		" 0/7 ": {Done: 0, Total: 7},
	} {
		got, err := ParseProgress(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"140%", "-1", "11/10", "3/0", "half", "3/x"} {
		_, err := ParseProgress(in)
		require.ErrorIs(t, err, ErrBadProgress, in)
	}
}

func TestProgressText(t *testing.T) {
	assert.Equal(t, "in progress", Progress{}.String())
	assert.Equal(t, "40%", Progress{Done: 40, Total: 100}.String())
	assert.Equal(t, "3/10 (30%)", Progress{Done: 3, Total: 10}.String())
	_, known := Progress{Done: 5}.Percent()
	assert.False(t, known, "no total means the end is not known")
}

func TestProgressItemUpdatesInPlaceUntilResolved(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	a, err := e.Emit(EmitSpec{Key: "build", Title: "Building", Severity: Badge, Progress: &Progress{Total: 40}}, t0)
	require.NoError(t, err)
	assert.Equal(t, Firing, a.State)
	assert.Equal(t, Progress{Total: 40}, *a.Progress)

	a, err = e.Emit(EmitSpec{Key: "build", Progress: &Progress{Done: 12, Total: 40}}, t0.Add(time.Second))
	require.NoError(t, err, "a later push needs no title")
	assert.Equal(t, "Building", a.Title)
	assert.Equal(t, Badge, a.Severity)
	assert.Equal(t, Progress{Done: 12, Total: 40}, *a.Progress)
	last := r.events[len(r.events)-1]
	assert.Equal(t, EvUpdate, last.Kind)
	assert.Equal(t, NoteProgress, last.Note)

	before := len(r.events)
	_, err = e.Emit(EmitSpec{Key: "build", Progress: &Progress{Done: 12, Total: 40}}, t0.Add(2*time.Second))
	require.NoError(t, err)
	assert.Len(t, r.events, before, "the same value sends nothing")

	a, err = e.Emit(EmitSpec{Key: "build", Body: "linking", Progress: &Progress{Done: 30, Total: 40}}, t0.Add(3*time.Second))
	require.NoError(t, err)
	assert.Equal(t, "linking", a.Body)
	assert.Equal(t, "changed", r.events[len(r.events)-1].Note, "a new body is more than a tick")

	assert.Equal(t, 0, r.count(EvNotify), "a badge item never pops")
	a, err = e.Emit(EmitSpec{Key: "build", Resolve: true}, t0.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, Resolved, a.State)
}

func TestEndedProgressParsesAndPrints(t *testing.T) {
	for _, in := range []string{"ended", " Ended "} {
		got, err := ParseProgress(in)
		require.NoError(t, err, in)
		assert.Equal(t, Progress{Ended: true}, got, in)
	}
	for in, want := range map[string]string{"succeeded": Succeeded, " FAILED ": Failed} {
		got, err := ParseProgress(in)
		require.NoError(t, err, in)
		assert.Equal(t, Progress{Ended: true, Result: want}, got, in)
		assert.Equal(t, want, got.String())
	}
	require.ErrorIs(t, Progress{Result: Failed}.check(), ErrBadProgress, "work that runs has no result")
	require.ErrorIs(t, Progress{Ended: true, Result: "meh"}.check(), ErrBadProgress)
	_, err := New(nil, nil).Emit(EmitSpec{Key: "k", Title: "t", Progress: &Progress{Result: Succeeded}}, t0)
	require.ErrorIs(t, err, ErrBadProgress)

	p := Progress{Done: 3, Total: 10, Ended: true}
	assert.Equal(t, "ended", p.String())
	_, known := p.Percent()
	assert.False(t, known, "work that is over has no percent")

	a := Alert{}
	assert.False(t, a.Runs() || a.Ended(), "an alert with no progress is no work")
	a.Progress = &Progress{}
	assert.True(t, a.Runs() && !a.Ended())
	a.Progress = &Progress{Ended: true}
	assert.True(t, a.Ended() && !a.Runs())
}

func TestWorkThatEndsKeepsItsAlertAndPopsAgainWhenItRunsAgain(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	_, err := e.Emit(EmitSpec{Key: "build", Title: "Building", Severity: Banner, Repeat: time.Minute, Progress: &Progress{Total: 40}}, t0)
	require.NoError(t, err)
	require.Equal(t, 1, r.count(EvNotify))

	a, err := e.Emit(EmitSpec{Key: "build", Progress: &Progress{Ended: true}}, t0.Add(time.Second))
	require.NoError(t, err)
	assert.Equal(t, Firing, a.State, "work that is over stays until something resolves it")
	assert.True(t, a.Ended())
	last := r.events[len(r.events)-1]
	assert.Equal(t, EvUpdate, last.Kind)
	assert.Equal(t, NoteEnded, last.Note, "the end is more than a tick: it gets a history row")
	assert.Equal(t, 1, r.count(EvNotify), "the end of work that is on screen pops nothing new")

	e.Tick(t0.Add(time.Hour))
	assert.Equal(t, 1, r.count(EvNotify), "work that is over does not repeat")

	a, err = e.Emit(EmitSpec{Key: "build", Progress: &Progress{Done: 1, Total: 40}}, t0.Add(2*time.Hour))
	require.NoError(t, err)
	assert.True(t, a.Runs())
	assert.Equal(t, 2, r.count(EvNotify), "work that runs again pops again, because its card went")
	assert.Equal(t, NoteProgress, r.events[len(r.events)-2].Note)
}

func TestACheckCanEndItsWork(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	rule := Rule{Name: "build", Severity: Banner}
	run := func(p Progress, title string, at time.Time) {
		e.ObserveCheck("ci", []RuleResult{{Rule: rule, Instances: []Instance{{Key: "7", Title: title, Progress: &p}}}}, at)
	}
	run(Progress{Done: 4, Total: 100}, "build #7", t0)
	run(Progress{Ended: true}, "build #7 ABORTED", t0.Add(time.Minute))
	a := e.Snapshot()[0]
	assert.True(t, a.Ended())
	assert.Equal(t, Firing, a.State)
	assert.Equal(t, 1, r.count(EvNotify))
	before := len(r.events)
	run(Progress{Ended: true}, "build #7 ABORTED", t0.Add(2*time.Minute))
	assert.Len(t, r.events, before, "a run that changes nothing sends nothing, so the card keeps its countdown")

	e2 := New(r.sink, nil)
	e2.ObserveCheck("ci", []RuleResult{{Rule: rule, Instances: []Instance{{Key: "8", Title: "build #8 FAILURE", Progress: &Progress{Ended: true}}}}}, t0)
	assert.Equal(t, 2, r.count(EvNotify), "work that is first seen over pops one time")
}

func TestProgressNeedsATitleFirstAndAValidValue(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Key: "build", Progress: &Progress{Done: 1, Total: 2}}, t0)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorContains(t, err, "a new alert needs a title")

	_, err = e.Emit(EmitSpec{Key: "build", Title: "Building", Progress: &Progress{Done: 3, Total: 2}}, t0)
	require.ErrorIs(t, err, ErrBadProgress)
	assert.Empty(t, e.Snapshot())
}

func TestProgressTTLIsAHeartbeat(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Key: "build", Title: "Building", TTL: time.Minute, Progress: &Progress{}}, t0)
	require.NoError(t, err)
	_, err = e.Emit(EmitSpec{Key: "build", TTL: time.Minute, Progress: &Progress{Done: 1, Total: 2}}, t0.Add(50*time.Second))
	require.NoError(t, err)
	e.Tick(t0.Add(90 * time.Second))
	assert.Equal(t, Firing, e.Snapshot()[0].State, "a call inside the TTL keeps the item")
	e.Tick(t0.Add(3 * time.Minute))
	assert.Equal(t, Resolved, e.Snapshot()[0].State, "the item goes when the calls stop")
}

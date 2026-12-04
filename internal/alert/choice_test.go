package alert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ask(t *testing.T, e *Engine, now time.Time, choices ...string) Alert {
	t.Helper()
	a, err := e.Emit(EmitSpec{Key: "q", Title: "allow it?", Severity: Page, Choices: choices}, now)
	require.NoError(t, err)
	return a
}

func TestAnswerResolvesAndCarriesTheChoice(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	a := ask(t, e, t0, "Allow", "Deny")
	assert.Equal(t, []string{"Allow", "Deny"}, a.Choices)

	a, err := e.Answer(a.ID, "Deny", t0.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, Resolved, a.State)
	assert.Equal(t, "Deny", a.Answer)

	last := r.events[len(r.events)-1]
	assert.Equal(t, EvResolve, last.Kind)
	assert.Equal(t, "Deny", last.Alert.Answer, "the resolve event carries the answer to every client")
	assert.Equal(t, "answered: Deny", last.Note)

	_, err = e.Answer(a.ID, "Allow", t0.Add(2*time.Minute))
	require.ErrorIs(t, err, ErrNotFound, "a resolved alert takes no second answer")
}

func TestAnswerRejectsWhatWasNotOffered(t *testing.T) {
	e := New(nil, nil)
	a := ask(t, e, t0, "Allow", "Deny")
	_, err := e.Answer(a.ID, "Maybe", t0)
	require.ErrorIs(t, err, ErrBadChoice)
	require.ErrorContains(t, err, `"Maybe" is not one of Allow, Deny`)
	assert.Equal(t, Firing, e.Snapshot()[0].State, "a bad answer leaves the alert as it was")

	plain, err := e.Emit(EmitSpec{Key: "plain", Title: "no question", Severity: Banner}, t0)
	require.NoError(t, err)
	_, err = e.Answer(plain.ID, "Allow", t0)
	require.ErrorIs(t, err, ErrBadChoice)
	require.ErrorContains(t, err, "takes no answer")
}

func TestEmitRejectsBadChoiceLists(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Key: "q", Title: "x", Choices: []string{"Yes", " "}}, t0)
	require.ErrorIs(t, err, ErrBadChoice)
	_, err = e.Emit(EmitSpec{Key: "q", Title: "x", Choices: []string{"Yes", "Yes"}}, t0)
	require.ErrorIs(t, err, ErrBadChoice)
	assert.Empty(t, e.Snapshot(), "a rejected emit makes no alert")
}

func TestChangedChoicesSendAnUpdate(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	ask(t, e, t0, "Allow", "Deny")
	before := r.count(EvUpdate)
	ask(t, e, t0, "Allow", "Deny")
	assert.Equal(t, before, r.count(EvUpdate), "the same choices are not a change")
	ask(t, e, t0, "Allow", "Deny", "Later")
	assert.Equal(t, before+1, r.count(EvUpdate))
}

func TestAskAgainAfterAnAnswerStartsClean(t *testing.T) {
	e := New(nil, nil)
	a := ask(t, e, t0, "Allow", "Deny")
	_, err := e.Answer(a.ID, "Allow", t0)
	require.NoError(t, err)
	again := ask(t, e, t0.Add(time.Hour), "Allow", "Deny")
	assert.Equal(t, Firing, again.State)
	assert.Empty(t, again.Answer, "an old answer does not leak into a new question")
}

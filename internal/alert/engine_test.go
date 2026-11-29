package alert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rec struct{ events []Event }

func (r *rec) sink(e Event) { r.events = append(r.events, e) }

func (r *rec) kinds() []EventKind {
	var out []EventKind
	for _, e := range r.events {
		out = append(out, e.Kind)
	}
	return out
}

func (r *rec) count(k EventKind) int {
	n := 0
	for _, e := range r.events {
		if e.Kind == k {
			n++
		}
	}
	return n
}

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func rule(sev Severity, forD, repeat time.Duration) Rule {
	return Rule{Name: "r", Severity: sev, For: forD, Repeat: repeat}
}

func inst(keys ...string) []Instance {
	var out []Instance
	for _, k := range keys {
		out = append(out, Instance{Key: k, Title: "t " + k})
	}
	return out
}

func TestNewKeyFiresAndPops(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("a")}}, t0)
	assert.Equal(t, []EventKind{EvUpdate, EvNotify}, r.kinds())
	snap := e.Snapshot()
	require.Len(t, snap, 1)
	assert.Equal(t, "ci/r/a", snap[0].ID)
	assert.Equal(t, Firing, snap[0].State)
}

func TestSteadyKeyStaysSilent(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	for i := range 5 {
		e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("a")}}, t0.Add(time.Duration(i)*time.Minute))
	}
	assert.Equal(t, 1, r.count(EvNotify), "a key that stays active must pop once")
}

func TestMissingKeyResolves(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("a", "b")}}, t0)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("b")}}, t0.Add(time.Minute))
	assert.Equal(t, 1, r.count(EvResolve))
	byID := map[string]State{}
	for _, a := range e.Snapshot() {
		byID[a.ID] = a.State
	}
	assert.Equal(t, Resolved, byID["ci/r/a"])
	assert.Equal(t, Firing, byID["ci/r/b"])
}

func TestForHoldsBackFlapping(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	rr := rule(Page, 5*time.Minute, 0)
	e.ObserveCheck("x", []RuleResult{{rr, inst("a")}}, t0)
	e.ObserveCheck("x", []RuleResult{{rr, nil}}, t0.Add(time.Minute))
	assert.Equal(t, 0, r.count(EvNotify))
	assert.Equal(t, 1, r.count(EvRemove), "a pending key that clears is dropped, not resolved")
	assert.Empty(t, e.Snapshot())

	e.ObserveCheck("x", []RuleResult{{rr, inst("a")}}, t0.Add(2*time.Minute))
	e.ObserveCheck("x", []RuleResult{{rr, inst("a")}}, t0.Add(6*time.Minute))
	assert.Equal(t, 0, r.count(EvNotify), "4 minutes is under for=5m")
	e.ObserveCheck("x", []RuleResult{{rr, inst("a")}}, t0.Add(7*time.Minute))
	assert.Equal(t, 1, r.count(EvNotify))
}

func TestRepeatRenotifiesOnlyWhileUnacked(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("x", []RuleResult{{rule(Banner, 0, time.Hour), inst("a")}}, t0)
	e.Tick(t0.Add(30 * time.Minute))
	assert.Equal(t, 1, r.count(EvNotify))
	e.Tick(t0.Add(time.Hour))
	assert.Equal(t, 2, r.count(EvNotify))
	_, err := e.Ack("x/r/a", t0.Add(61*time.Minute))
	require.NoError(t, err)
	e.Tick(t0.Add(3 * time.Hour))
	assert.Equal(t, 2, r.count(EvNotify), "an acked alert must not repeat")
}

func TestBadgeAndLogNeverPop(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("x", []RuleResult{{rule(Badge, 0, 0), inst("a")}, {Rule{Name: "l", Severity: Log}, inst("b")}}, t0)
	assert.Equal(t, 0, r.count(EvNotify))
	assert.Len(t, e.Snapshot(), 2)
}

func TestSilenceDefersFirstPop(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("x", []RuleResult{{rule(Badge, 0, 0), inst("a")}}, t0)
	_, err := e.Silence("x/r/a", t0.Add(time.Hour), t0)
	require.NoError(t, err)
	e.ObserveCheck("x", []RuleResult{{rule(Page, 0, 0), inst("a")}}, t0.Add(time.Minute))
	assert.Equal(t, 0, r.count(EvNotify), "silenced")
	e.Tick(t0.Add(time.Hour))
	assert.Equal(t, 1, r.count(EvNotify), "the pop arrives when the silence ends")
	assert.True(t, e.Snapshot()[0].SilencedUntil.IsZero())
}

func TestUnsilencePopsAtOnce(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	_, err := e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Badge}, t0)
	require.NoError(t, err)
	_, err = e.Silence("emit/event/k", t0.Add(time.Hour), t0)
	require.NoError(t, err)
	_, err = e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Page}, t0)
	require.NoError(t, err)
	assert.Equal(t, 0, r.count(EvNotify))
	_, err = e.Unsilence("emit/event/k", t0.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, r.count(EvNotify))
}

func TestMuteDefersUntilItEnds(t *testing.T) {
	r := &rec{}
	quiet := func(s Severity, now time.Time) bool { return s < Page && now.Before(t0.Add(time.Hour)) }
	e := New(r.sink, quiet)
	e.ObserveCheck("x", []RuleResult{{rule(Banner, 0, 0), inst("a")}, {Rule{Name: "p", Severity: Page}, inst("b")}}, t0)
	require.Equal(t, 1, r.count(EvNotify), "the page passes the quiet hours")
	assert.Equal(t, "x/p/b", r.events[len(r.events)-1].Alert.ID)
	e.Tick(t0.Add(time.Hour))
	assert.Equal(t, 2, r.count(EvNotify), "the banner arrives after the quiet hours")
}

func TestPause(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.Pause(t0.Add(time.Hour), t0)
	assert.Equal(t, t0.Add(time.Hour), e.PausedUntil(t0))
	_, err := e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Page}, t0)
	require.NoError(t, err)
	assert.Equal(t, 0, r.count(EvNotify))
	e.Pause(time.Time{}, t0.Add(time.Minute))
	assert.Equal(t, 1, r.count(EvNotify), "a resume releases the held pop")
	assert.True(t, e.PausedUntil(t0).IsZero())
}

func TestEmitTTLAndResolve(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	a, err := e.Emit(EmitSpec{Source: "backup", Key: "nightly", Title: "failed", Severity: Banner, TTL: time.Hour}, t0)
	require.NoError(t, err)
	assert.Equal(t, "backup/event/nightly", a.ID)
	assert.True(t, a.Emitted)
	e.Tick(t0.Add(time.Hour))
	assert.Equal(t, Resolved, e.Snapshot()[0].State)

	_, err = e.Emit(EmitSpec{Source: "backup", Key: "nightly", Title: "failed", Severity: Banner}, t0.Add(2*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 2, r.count(EvNotify), "a re-emit after resolve is a new alert")
	_, err = e.Emit(EmitSpec{Source: "backup", Key: "nightly", Resolve: true}, t0.Add(3*time.Hour))
	require.NoError(t, err)
	_, err = e.Emit(EmitSpec{Source: "backup", Key: "nightly", Resolve: true}, t0.Add(3*time.Hour))
	require.ErrorIs(t, err, ErrNotFound)
}

func TestEmitValidation(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Title: "x"}, t0)
	require.ErrorContains(t, err, "key is required")
	_, err = e.Emit(EmitSpec{Key: "k"}, t0)
	require.ErrorContains(t, err, "title is required")
}

func TestEmitSeverityRaiseRepops(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	_, err := e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Banner}, t0)
	require.NoError(t, err)
	_, err = e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Banner}, t0.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, r.count(EvNotify))
	_, err = e.Emit(EmitSpec{Key: "k", Title: "x", Severity: Page}, t0.Add(2*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 2, r.count(EvNotify))
}

func TestEmittedAlertsSurviveCheckResults(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Emit(EmitSpec{Source: "ci", Rule: "r", Key: "pushed", Title: "x", Severity: Banner}, t0)
	require.NoError(t, err)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), nil}}, t0)
	assert.Equal(t, Firing, e.Snapshot()[0].State)
	e.Reconcile(func(string, string) bool { return false }, t0)
	assert.Equal(t, Firing, e.Snapshot()[0].State)
}

func TestReconcileResolvesRemovedRules(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("a")}, {Rule{Name: "slow", For: time.Hour}, inst("p")}}, t0)
	e.Reconcile(func(src, rl string) bool { return false }, t0.Add(time.Minute))
	assert.Equal(t, 1, r.count(EvResolve))
	assert.Equal(t, 1, r.count(EvRemove))
}

func TestAckResolveErrors(t *testing.T) {
	e := New(nil, nil)
	_, err := e.Ack("nope", t0)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.Silence("nope", t0, t0)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.Unsilence("nope", t0)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.Resolve("nope", t0)
	require.ErrorIs(t, err, ErrNotFound)

	e.ObserveCheck("x", []RuleResult{{rule(Banner, 0, 0), inst("a")}}, t0)
	a, err := e.Resolve("x/r/a", t0)
	require.NoError(t, err)
	assert.Equal(t, Resolved, a.State)
	_, err = e.Ack("x/r/a", t0)
	require.ErrorIs(t, err, ErrNotFound, "a resolved alert cannot be acked")
}

func TestRetentionRemovesResolved(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("x", []RuleResult{{rule(Banner, 0, 0), inst("a")}}, t0)
	e.ObserveCheck("x", []RuleResult{{rule(Banner, 0, 0), nil}}, t0)
	e.Tick(t0.Add(DefaultRetention))
	assert.Empty(t, e.Snapshot())
	assert.Equal(t, 1, r.count(EvRemove))
}

func TestContentChangeSendsUpdate(t *testing.T) {
	r := &rec{}
	e := New(r.sink, nil)
	e.ObserveCheck("x", []RuleResult{{rule(Badge, 0, 0), []Instance{{Key: "a", Title: "1"}}}}, t0)
	e.ObserveCheck("x", []RuleResult{{rule(Badge, 0, 0), []Instance{{Key: "a", Title: "2"}}}}, t0)
	assert.Equal(t, "2", r.events[len(r.events)-1].Alert.Title)
	assert.Equal(t, "changed", r.events[len(r.events)-1].Note)
}

func TestFind(t *testing.T) {
	e := New(nil, nil)
	e.ObserveCheck("ci", []RuleResult{{rule(Banner, 0, 0), inst("alpha", "beta")}}, t0)
	id, err := e.Find("ci/r/alpha")
	require.NoError(t, err)
	assert.Equal(t, "ci/r/alpha", id)
	id, err = e.Find("bet")
	require.NoError(t, err)
	assert.Equal(t, "ci/r/beta", id)
	_, err = e.Find("ci/")
	require.ErrorContains(t, err, "matches 2 alerts")
	_, err = e.Find("zzz")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestLoadAndSort(t *testing.T) {
	e := New(nil, nil)
	e.Load([]Alert{
		{ID: "a", State: Resolved, Severity: Page},
		{ID: "b", State: Firing, Severity: Badge},
		{ID: "c", State: Firing, Severity: Page},
		{ID: "d", State: Acked, Severity: Page},
	})
	var ids []string
	for _, a := range e.Snapshot() {
		ids = append(ids, a.ID)
	}
	assert.Equal(t, []string{"c", "b", "d", "a"}, ids)
}

func TestSeverityParseAndJSON(t *testing.T) {
	s, err := ParseSeverity(" Page ")
	require.NoError(t, err)
	assert.Equal(t, Page, s)
	_, err = ParseSeverity("loud")
	require.ErrorContains(t, err, "unknown severity")
	assert.Equal(t, "severity(9)", Severity(9).String())

	b, err := s.MarshalJSON()
	require.NoError(t, err)
	assert.JSONEq(t, `"page"`, string(b))
	var back Severity
	require.NoError(t, back.UnmarshalJSON([]byte(`"badge"`)))
	assert.Equal(t, Badge, back)
	require.Error(t, back.UnmarshalJSON([]byte(`"nope"`)))
	require.Error(t, back.UnmarshalJSON([]byte(`3`)))
}

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestRuleProgress(t *testing.T) {
	r := ruleFrom(t, `<alert over="jobs" key="{{ .name }}" severity="badge"><title>t</title><progress><value name="done"/>/<value name="total"/></progress></alert>`)
	got, err := r.Evaluate(decode(t, `{"jobs":[{"name":"a","done":3,"total":10}]}`))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, alert.Progress{Done: 3, Total: 10}, *got[0].Progress)

	_, err = r.Evaluate(decode(t, `{"jobs":[{"name":"a","done":11,"total":10}]}`))
	require.ErrorIs(t, err, alert.ErrBadProgress)
	require.ErrorContains(t, err, "<progress>")
}

func TestRuleProgressPercentAndUnknownEnd(t *testing.T) {
	r := ruleFrom(t, `<alert severity="badge"><title>t</title><progress>{{ .pct }}%</progress></alert>`)
	got, err := r.Evaluate(decode(t, `{"pct":40}`))
	require.NoError(t, err)
	assert.Equal(t, alert.Progress{Done: 40, Total: 100}, *got[0].Progress)

	r = ruleFrom(t, `<alert severity="badge"><title>t</title><progress>{{ if .result }}ended{{ else }}{{ .pct }}%{{ end }}</progress></alert>`)
	got, err = r.Evaluate(decode(t, `{"pct":40,"result":"ABORTED"}`))
	require.NoError(t, err)
	assert.Equal(t, alert.Progress{Ended: true}, *got[0].Progress, "a rule can say that the work is over")

	r = ruleFrom(t, `<alert severity="badge"><title>t</title><progress/></alert>`)
	got, err = r.Evaluate(decode(t, `{}`))
	require.NoError(t, err)
	assert.Equal(t, alert.Progress{}, *got[0].Progress, "an empty value is work with no known end")

	r = ruleFrom(t, `<alert severity="badge"><title>t</title><progress>{{ fail "p" }}</progress></alert>`)
	_, err = r.Evaluate(decode(t, `{}`))
	require.ErrorContains(t, err, "<progress>")
}

func TestRuleWithNoProgressElement(t *testing.T) {
	r := ruleFrom(t, `<alert severity="badge"><title>t</title></alert>`)
	got, err := r.Evaluate(decode(t, `{}`))
	require.NoError(t, err)
	assert.Nil(t, got[0].Progress)

	_, err = Parse(doc(`<check name="a" run="x"><alert severity="page"><title>t</title><progress>1/2</progress><progress>2/2</progress></alert></check>`))
	require.ErrorContains(t, err, "more than once")
}

package runner

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestCheckRuleSetsProgress(t *testing.T) {
	c := parse(t, `<check name="job" run="echo '{&quot;done&quot;:3,&quot;total&quot;:10}'"><alert name="run" severity="badge"><title>Backup</title><progress><value name="done"/>/<value name="total"/></progress></alert></check>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	require.NoError(t, r.RunCheck(context.Background(), c.Checks[0]))
	a := byID(e)["job/run/run"]
	assert.Equal(t, alert.Firing, a.State)
	require.NotNil(t, a.Progress)
	assert.Equal(t, alert.Progress{Done: 3, Total: 10}, *a.Progress)

	c.Checks[0].Run = `echo '{"done":7,"total":10}'`
	require.NoError(t, r.RunCheck(context.Background(), c.Checks[0]))
	assert.Equal(t, alert.Progress{Done: 7, Total: 10}, *byID(e)["job/run/run"].Progress)
}

func TestStreamRuleSetsProgress(t *testing.T) {
	c := parse(t, `<stream name="s" run="true"><alert key="{{ .job }}" severity="badge"><title>t</title><progress>{{ .pct }}%</progress></alert></stream>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	require.NoError(t, r.StreamLine(c.Streams[0], `{"job":"a","pct":25}`))
	require.NoError(t, r.StreamLine(c.Streams[0], `{"job":"a","pct":50}`))
	assert.Equal(t, alert.Progress{Done: 50, Total: 100}, *byID(e)["s/alert/a"].Progress)
	require.ErrorIs(t, r.StreamLine(c.Streams[0], `{"job":"a","pct":150}`), alert.ErrBadProgress)
}

package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
	"github.com/wow-look-at-my/tray-tool/internal/config"
)

func parse(t *testing.T, body string) *config.Config {
	c, err := config.Parse([]byte("<monitor>" + body + "</monitor>"))
	require.NoError(t, err)
	return c
}

func byID(e *alert.Engine) map[string]alert.Alert {
	out := map[string]alert.Alert{}
	for _, a := range e.Snapshot() {
		out[a.ID] = a
	}
	return out
}

func TestRunCheckJSON(t *testing.T) {
	c := parse(t, `<check name="c" run="echo '{&quot;disks&quot;:[{&quot;dev&quot;:&quot;sda&quot;,&quot;errors&quot;:3},{&quot;dev&quot;:&quot;sdb&quot;,&quot;errors&quot;:0}],&quot;id&quot;:12345678901}'">
		<alert name="d" over="disks" key="{{ .dev }}" severity="page" when="{{ gt .errors 0 }}"><title><value name="dev"/>: <value name="errors"/> errors</title></alert>
		<alert name="id" severity="badge"><title>id <value name="id"/></title></alert>
	</check>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	r.Start(&config.Config{})
	require.NoError(t, r.RunCheck(context.Background(), c.Checks[0]))
	got := byID(e)
	require.Len(t, got, 2)
	assert.Equal(t, "sda: 3 errors", got["c/d/sda"].Title)
	assert.Equal(t, "id 12345678901", got["c/id/id"].Title, "a large integer renders exactly")
}

func TestRunCheckFailureThreshold(t *testing.T) {
	c := parse(t, `<check name="c" run="echo boom >&amp;2; exit 3" failures="2"><alert severity="page"><title>t</title></alert></check>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	r.status = map[string]*Status{"c": {Name: "c"}}

	err := r.RunCheck(context.Background(), c.Checks[0])
	require.ErrorContains(t, err, "exit status 3: boom")
	assert.Empty(t, e.Snapshot(), "one failure makes no noise")
	require.Error(t, r.RunCheck(context.Background(), c.Checks[0]))
	h := byID(e)["c/health/health"]
	assert.Equal(t, alert.Firing, h.State)
	assert.Equal(t, alert.Badge, h.Severity)
	assert.Contains(t, h.Body, "2 failures in a row")
	assert.Equal(t, 2, r.Statuses()[0].Failures)

	c.Checks[0].Run = "echo '{}'"
	require.NoError(t, r.RunCheck(context.Background(), c.Checks[0]))
	assert.Equal(t, alert.Resolved, byID(e)["c/health/health"].State)
	st := r.Statuses()[0]
	assert.Equal(t, 0, st.Failures)
	assert.Empty(t, st.LastErr)
}

func TestFailedRunKeepsAlerts(t *testing.T) {
	c := parse(t, `<check name="c" run="echo '[1]'"><alert key="{{ . }}" severity="badge"><title>t</title></alert></check>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	require.NoError(t, r.RunCheck(context.Background(), c.Checks[0]))
	c.Checks[0].Run = "exit 1"
	require.Error(t, r.RunCheck(context.Background(), c.Checks[0]))
	assert.Equal(t, alert.Firing, byID(e)["c/alert/1"].State, "a failed run must not resolve anything")
}

func TestExecModes(t *testing.T) {
	ctx := context.Background()
	ch := &config.Check{Run: "printf 'a\\n\\n b\\n'; exit 2", Decode: config.DecodeExit, Timeout: 5 * time.Second}
	v, err := Exec(ctx, ch)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"exit": int64(2), "stdout": "a\n\n b\n", "stderr": ""}, v)

	ch.Decode = config.DecodeLines
	ch.Run = "printf 'a\\r\\n\\n b\\n'"
	v, err = Exec(ctx, ch)
	require.NoError(t, err)
	assert.Equal(t, []any{"a", " b"}, v)

	ch.Decode = config.DecodeJSON
	ch.Run = "echo not json"
	_, err = Exec(ctx, ch)
	require.ErrorContains(t, err, "decode JSON")

	ch.Run = "echo '1 2'"
	_, err = Exec(ctx, ch)
	require.ErrorContains(t, err, "more than one JSON value")

	ch.Run = "sleep 5"
	ch.Timeout = 100 * time.Millisecond
	start := time.Now()
	_, err = Exec(ctx, ch)
	require.ErrorContains(t, err, "timed out")
	assert.Less(t, time.Since(start), 4*time.Second)

	ch.Run = "{{ fail \"x\" }}"
	_, err = Exec(ctx, ch)
	require.ErrorContains(t, err, "render command")
}

func TestDecodeJSONNumbers(t *testing.T) {
	v, err := DecodeJSON([]byte(`{"i":12345678901234,"f":1.5,"big":1e400,"a":[1,2.5]}`))
	require.NoError(t, err)
	m := v.(map[string]any)
	assert.Equal(t, int64(12345678901234), m["i"])
	assert.InDelta(t, 1.5, m["f"], 0)
	assert.Equal(t, "1e400", m["big"])
	assert.Equal(t, []any{int64(1), 2.5}, m["a"])
}

func TestCapBuffer(t *testing.T) {
	var b capBuffer
	_, err := b.Write(make([]byte, maxOutput+1))
	require.Error(t, err)
	assert.True(t, b.over)
	assert.Equal(t, "...cde", tail("abcde", 3))
	assert.Equal(t, "ab", tail(" ab ", 3))
}

func streamConfig(t *testing.T, decode string) *config.Stream {
	c := parse(t, `<stream name="j" run="true" decode="`+decode+`">
		<alert name="u" key="{{ .unit }}" when="unit" severity="banner" ttl="10m"><title><value name="unit"/> failed</title><body><value name="msg"/></body></alert>
	</stream>`)
	return c.Streams[0]
}

func TestReadStream(t *testing.T) {
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	st := streamConfig(t, config.DecodeNDJSON)
	r.status = map[string]*Status{"j": {Name: "j"}}
	r.ReadStream(st, strings.NewReader("{\"unit\":\"a.service\",\"msg\":\"x\"}\n\nnot json\n{\"msg\":\"no unit\"}\n{\"unit\":\"b.service\"}\n"))
	got := byID(e)
	require.Len(t, got, 2)
	a := got["j/u/a.service"]
	assert.Equal(t, "a.service failed", a.Title)
	assert.Equal(t, "x", a.Body)
	assert.True(t, a.Emitted)
	assert.False(t, a.ExpiresAt.IsZero(), "stream alerts carry the ttl")
	assert.False(t, r.Statuses()[0].LastOK.IsZero())
}

func TestStreamLineText(t *testing.T) {
	c := parse(t, `<stream name="t" run="true" decode="text"><alert key="{{ . }}" severity="badge"><title>{{ . }}</title></alert></stream>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	require.NoError(t, r.StreamLine(c.Streams[0], "hello"))
	assert.Equal(t, "hello", byID(e)["t/alert/hello"].Title)

	bad := parse(t, `<stream name="t" run="true" decode="text"><alert key="{{ fail &quot;k&quot; }}" severity="badge"><title>x</title></alert></stream>`)
	require.Error(t, r.StreamLine(bad.Streams[0], "hello"))
}

func TestRunStream(t *testing.T) {
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	st := streamConfig(t, config.DecodeNDJSON)
	st.Run = `echo '{"unit":"z"}'`
	require.NoError(t, r.RunStream(context.Background(), st))
	assert.Contains(t, byID(e), "j/u/z")

	st.Run = "echo bad >&2; exit 4"
	require.ErrorContains(t, r.RunStream(context.Background(), st), "bad")
	st.Run = "{{ fail \"x\" }}"
	require.ErrorContains(t, r.RunStream(context.Background(), st), "render command")
}

func TestStartRunsAndStops(t *testing.T) {
	c := parse(t, `<check name="c" run="echo '[&quot;k&quot;]'" every="1s"><alert key="{{ . }}" severity="badge"><title>t</title></alert></check>
		<stream name="s" run="exit 1"><alert key="{{ .k }}" severity="badge"><title>t</title></alert></stream>`)
	e := alert.New(nil, nil)
	r := New(e, time.Now)
	r.Start(c)
	require.Eventually(t, func() bool { return len(byID(e)) > 0 }, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		for _, s := range r.Statuses() {
			if s.Name == "s" && s.Failures > 0 {
				return true
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
	r.Stop()
	sts := r.Statuses()
	require.Len(t, sts, 2)
	assert.Equal(t, "check", sts[0].Kind)
	assert.Equal(t, 1, sts[0].Active)
	assert.Equal(t, "stream", sts[1].Kind)
	assert.Contains(t, sts[1].LastErr, "exit status 1")
}

func TestLimitWriter(t *testing.T) {
	var b strings.Builder
	w := &limitWriter{w: &b, n: 3}
	n, err := w.Write([]byte("abcd"))
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	n, err = w.Write([]byte("ef"))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, "abc", b.String())
}

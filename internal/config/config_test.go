package config

import _ "embed"

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

func TestExampleParses(t *testing.T) {
	c, err := Parse(Example)
	require.NoError(t, err)
	require.Len(t, c.Checks, 3)
	assert.Equal(t, `{{ .done }}/{{ .total }}`, c.Checks[2].Rules[0].Progress)
	require.Len(t, c.Streams, 1)
	require.Len(t, c.Quiet, 1)

	ci := c.Checks[0]
	assert.Equal(t, "ci", ci.Name)
	assert.Equal(t, time.Minute, ci.Every)
	assert.Equal(t, DecodeJSON, ci.Decode)
	assert.Equal(t, DefaultFailures, ci.Failures)
	assert.Contains(t, ci.Run, "gh run list")
	assert.Equal(t, `CI failed: {{ .name }}`, ci.Rules[0].Title)

	disk := c.Checks[1]
	assert.Equal(t, DecodeExit, disk.Decode)
	assert.Equal(t, 10*time.Minute, disk.Rules[0].For)
	assert.Equal(t, alert.Page, disk.Rules[0].Severity)
	assert.Equal(t, "full", disk.Rules[0].Key, "key defaults to the rule name")

	j := c.Streams[0]
	assert.Equal(t, DecodeNDJSON, j.Decode)
	assert.Equal(t, time.Hour, j.Rules[0].TTL)
	assert.Equal(t, `{{ truthy ._SYSTEMD_UNIT }}`, j.Rules[0].When)
}

func doc(body string) []byte { return []byte("<monitor>" + body + "</monitor>") }

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"<nope/>": "unknown element <nope>",
		`<check run="x"><alert severity="page"><title>t</title></alert></check>`:                          "name= is required",
		`<check name="a"><alert severity="page"><title>t</title></alert></check>`:                         "a command is required",
		`<check name="a" run="x" every="0.5s"><alert severity="page"><title>t</title></alert></check>`:    "at least 1s",
		`<check name="a" run="x" every="soon"><alert severity="page"><title>t</title></alert></check>`:    "every=",
		`<check name="a" run="x" failures="0"><alert severity="page"><title>t</title></alert></check>`:    "failures=",
		`<check name="a" run="x" decode="ndjson"><alert severity="page"><title>t</title></alert></check>`: "decode=",
		`<check name="a" run="x" bogus="1"><alert severity="page"><title>t</title></alert></check>`:       `unknown attribute "bogus"`,
		`<check name="a" run="x"/>`: "at least one <alert>",
		`<check name="a" run="x"><run>y</run><alert severity="page"><title>t</title></alert></check>`:                                                                              "keep one of them",
		`<check name="a"><run>y</run><run>z</run><alert severity="page"><title>t</title></alert></check>`:                                                                          "more than once",
		`<check name="a" run="x"><alert><title>t</title></alert></check>`:                                                                                                          "severity= is required",
		`<check name="a" run="x"><alert severity="loud"><title>t</title></alert></check>`:                                                                                          "unknown severity",
		`<check name="a" run="x"><alert severity="page"/></check>`:                                                                                                                 "<title> is required",
		`<check name="a" run="x"><alert severity="page" over="x"><title>t</title></alert></check>`:                                                                                 "key= is required",
		`<check name="a" run="x"><alert severity="page" name="a/b"><title>t</title></alert></check>`:                                                                               "must not contain /",
		`<check name="a" run="x"><alert severity="page" name="health"><title>t</title></alert></check>`:                                                                            "kept for the source health",
		`<check name="a" run="x"><alert severity="page" ttl="1h"><title>t</title></alert></check>`:                                                                                 `unknown attribute "ttl"`,
		`<check name="a" run="x"><alert severity="page" for="-1s"><title>t</title></alert></check>`:                                                                                "must not be negative",
		`<check name="a" run="x"><alert severity="page"><title>t</title><title>u</title></alert></check>`:                                                                          "more than once",
		`<check name="a" run="x"><alert severity="page"><title>t</title><icon/></alert></check>`:                                                                                   "unknown element <icon>",
		`<check name="a" run="x"><alert severity="page"><title>t</title></alert><alert severity="page"><title>t</title></alert></check>`:                                           "duplicate alert name",
		`<check name="a" run="x"><foo/></check>`:                                                                                                                                   "unknown element <foo>",
		`<check name="a" run="x"><alert severity="page"><title>t</title></alert></check><stream name="a" run="y"><alert key="k" severity="page"><title>t</title></alert></stream>`: "duplicate source name",
		`<stream name="s" run="y"><alert severity="page"><title>t</title></alert></stream>`:                                                                                        "key= is required",
		`<stream name="s" run="y" decode="json"><alert key="k" severity="page"><title>t</title></alert></stream>`:                                                                  "decode=",
		`<stream name="s" run="y"><alert key="k" severity="page" for="1m"><title>t</title></alert></stream>`:                                                                       `unknown attribute "for"`,
		`<quiet to="08:00"/>`:                           "from= is required",
		`<quiet from="23:00"/>`:                         "to= is required",
		`<quiet from="25:00" to="08:00"/>`:              "HH:MM",
		`<quiet from="23:00" to="8am"/>`:                "HH:MM",
		`<quiet from="08:00" to="08:00"/>`:              "must differ",
		`<quiet from="23:00" to="08:00" allow="loud"/>`: "unknown severity",
	}
	for body, want := range cases {
		_, err := Parse(doc(body))
		assert.ErrorContains(t, err, want, body)
	}
	_, err := Parse([]byte("<checks/>"))
	require.ErrorContains(t, err, "want <monitor>")
	_, err = Parse([]byte("<monitor"))
	require.Error(t, err)
	_, err = Parse([]byte(`<monitor color="red"/>`))
	require.ErrorContains(t, err, "unknown attribute")
}

func TestStreamDuplicateNames(t *testing.T) {
	_, err := Parse(doc(`<stream name="s" run="y"><alert key="k" severity="page"><title>t</title></alert></stream><stream name="s" run="y"><alert key="k" severity="page"><title>t</title></alert></stream>`))
	require.ErrorContains(t, err, "duplicate source name")
	_, err = Parse(doc(`<stream run="y"><alert key="k" severity="page"><title>t</title></alert></stream>`))
	require.ErrorContains(t, err, "name= is required")
	_, err = Parse(doc(`<stream name="s"><alert key="k" severity="page"><title>t</title></alert></stream>`))
	require.ErrorContains(t, err, "a command is required")
	_, err = Parse(doc(`<stream name="s" run="y" bad="1"><alert key="k" severity="page"><title>t</title></alert></stream>`))
	require.ErrorContains(t, err, "unknown attribute")
	_, err = Parse(doc(`<stream name="s" run="y"/>`))
	require.ErrorContains(t, err, "at least one")
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "m.xml")
	require.NoError(t, os.WriteFile(p, Example, 0o600))
	c, err := Load(p)
	require.NoError(t, err)
	assert.Equal(t, p, c.Path)

	require.NoError(t, os.WriteFile(p, []byte("<monitor><x/></monitor>"), 0o600))
	_, err = Load(p)
	require.ErrorContains(t, err, p)
	_, err = Load(filepath.Join(dir, "missing.xml"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func decode(t *testing.T, s string) any {
	var v any
	require.NoError(t, json.Unmarshal([]byte(s), &v))
	return v
}

func ruleFrom(t *testing.T, alertXML string) *Rule {
	c, err := Parse(doc(`<check name="c" run="x">` + alertXML + `</check>`))
	require.NoError(t, err)
	return c.Checks[0].Rules[0]
}

func TestEvaluateOverWithWhen(t *testing.T) {
	r := ruleFrom(t, testEvaluateOverWithWhenXml)
	data := decode(t, testEvaluateOverWithWhenJson)
	got, err := r.Evaluate(data)
	require.NoError(t, err)
	assert.Equal(t, []alert.Instance{
		{Key: "1", Title: "failed: build", Body: "run 1", URL: "https://x/1"},
		{Key: "3", Title: "failed: test", Body: "run 3"},
	}, got)
	assert.Equal(t, alert.Rule{Name: "f", Severity: alert.Badge}, r.EngineRule())
}

func TestEvaluateTopLevelArray(t *testing.T) {
	r := ruleFrom(t, `<alert key="{{ .n }}" severity="badge" when="bad"><title>x</title></alert>`)
	got, err := r.Evaluate(decode(t, `[{"n":"a","bad":true},{"n":"b"},{"n":"c","bad":"no"}]`))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "a", got[0].Key)

	r = ruleFrom(t, `<alert severity="badge"><title>x</title></alert>`)
	_, err = r.Evaluate(decode(t, `[1,2]`))
	require.ErrorContains(t, err, "key= is required")
}

func TestEvaluateSingleDocument(t *testing.T) {
	r := ruleFrom(t, `<alert name="full" severity="page" when="{{ ne .exit 0 }}"><title>disk full</title></alert>`)
	got, err := r.Evaluate(map[string]any{"exit": 1})
	require.NoError(t, err)
	assert.Equal(t, []alert.Instance{{Key: "full", Title: "disk full"}}, got)
	got, err = r.Evaluate(map[string]any{"exit": 0})
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestEvaluateMissingAndBadOver(t *testing.T) {
	r := ruleFrom(t, `<alert over="a.b" key="{{ . }}" severity="badge"><title>x</title></alert>`)
	got, err := r.Evaluate(decode(t, `{"a":{}}`))
	require.NoError(t, err)
	assert.Empty(t, got, "a missing path is no items")
	_, err = r.Evaluate(decode(t, `{"a":{"b":"str"}}`))
	require.ErrorContains(t, err, "not an array")
}

func TestEvaluateErrors(t *testing.T) {
	r := ruleFrom(t, `<alert over="x" key="{{ .k }}" severity="badge"><title>t</title></alert>`)
	_, err := r.Evaluate(decode(t, `{"x":[{"j":1}]}`))
	require.ErrorContains(t, err, "rendered empty")

	for _, a := range []string{
		`<alert over="x" key="{{ .k }}" when="{{ fail &quot;w&quot; }}" severity="badge"><title>t</title></alert>`,
		`<alert over="x" key="{{ fail &quot;k&quot; }}" severity="badge"><title>t</title></alert>`,
		`<alert over="x" key="{{ .k }}" severity="badge"><title>{{ fail "t" }}</title></alert>`,
		`<alert over="x" key="{{ .k }}" severity="badge"><title>t</title><body>{{ fail "b" }}</body></alert>`,
		`<alert over="x" key="{{ .k }}" severity="badge"><title>t</title><open>{{ fail "o" }}</open></alert>`,
	} {
		_, err := ruleFrom(t, a).Evaluate(decode(t, `{"x":[{"k":1}]}`))
		assert.Error(t, err, a)
	}
}

func TestEmptyTitleFallsBackToKey(t *testing.T) {
	r := ruleFrom(t, `<alert over="x" key="{{ .k }}" severity="badge"><title><value name="missing"/></title></alert>`)
	got, err := r.Evaluate(decode(t, `{"x":[{"k":"abc"}]}`))
	require.NoError(t, err)
	assert.Equal(t, "abc", got[0].Title)
}

func TestKeyAndWhenAsElements(t *testing.T) {
	r := ruleFrom(t, `<alert over="x" severity="badge"><key>{{ .k }}</key><when>{{ .on }}</when><title>t</title></alert>`)
	got, err := r.Evaluate(decode(t, `{"x":[{"k":"a","on":true},{"k":"b"}]}`))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "a", got[0].Key)
}

func TestRenderCommand(t *testing.T) {
	t.Setenv("BEACON_TEST_VAR", "hello")
	c, err := Parse(doc(`<check name="c"><run>echo <value name="env.BEACON_TEST_VAR"/></run><alert severity="badge"><title>t</title></alert></check>`))
	require.NoError(t, err)
	out, err := RenderCommand(c.Checks[0].Run)
	require.NoError(t, err)
	assert.Equal(t, "echo hello", out)
	out, err = RenderCommand("plain")
	require.NoError(t, err)
	assert.Equal(t, "plain", out)
	_, err = RenderCommand("{{ fail \"x\" }}")
	require.Error(t, err)
}

func at(h, m int) time.Time { return time.Date(2026, 3, 4, h, m, 0, 0, time.Local) }

func TestQuiet(t *testing.T) {
	c, err := Parse(doc(`<quiet from="23:00" to="08:00" allow="page, banner"/><quiet from="12:00" to="13:00"/>`))
	require.NoError(t, err)
	assert.True(t, c.Quiet[0].Contains(at(23, 30)))
	assert.True(t, c.Quiet[0].Contains(at(3, 0)))
	assert.False(t, c.Quiet[0].Contains(at(8, 0)))
	assert.False(t, c.Quiet[0].Contains(at(22, 59)))

	assert.True(t, c.Muted(alert.Badge, at(1, 0)))
	assert.False(t, c.Muted(alert.Page, at(1, 0)))
	assert.False(t, c.Muted(alert.Banner, at(1, 0)))
	assert.False(t, c.Muted(alert.Badge, at(10, 0)))
	assert.True(t, c.Muted(alert.Page, at(12, 30)), "no allow= mutes everything")
}

func TestKnown(t *testing.T) {
	c, err := Parse(Example)
	require.NoError(t, err)
	assert.True(t, c.Known("ci", "failed"))
	assert.True(t, c.Known("ci", HealthRule))
	assert.True(t, c.Known("journal", "unit"))
	assert.True(t, c.Known("journal", HealthRule))
	assert.False(t, c.Known("ci", "other"))
	assert.False(t, c.Known("journal", "other"))
	assert.False(t, c.Known("nope", "failed"))
}

//go:embed testdata/test-evaluate-over-with-when.xml
var testEvaluateOverWithWhenXml string

//go:embed testdata/test-evaluate-over-with-when.json
var testEvaluateOverWithWhenJson string

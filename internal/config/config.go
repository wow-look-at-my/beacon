// Package config loads the monitor file: the checks and streams the daemon
// runs, their alert rules, and the quiet hours. The file is XML in the
// api-dsl language, so <value>, <if> and <for> work as they do in api-cli.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	apidsl "github.com/wow-look-at-my/api-dsl"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/go-containers/set"
)

// Decode modes for command output.
const (
	DecodeJSON   = "json"
	DecodeLines  = "lines"
	DecodeExit   = "exit"
	DecodeNDJSON = "ndjson"
	DecodeText   = "text"
)

// Config is a loaded monitor file.
type Config struct {
	Path    string
	Checks  []*Check
	Streams []*Stream
	Quiet   []Quiet
}

// Check is a command that runs on a schedule. Each run gives the complete
// set of active keys for each of its rules.
type Check struct {
	Name     string
	Run      string
	Every    time.Duration
	Timeout  time.Duration
	Failures int
	Decode   string
	Rules    []*Rule
}

// Stream is a long-running command. Each output line is one event.
type Stream struct {
	Name   string
	Run    string
	Decode string
	Rules  []*Rule
}

// Rule turns decoded output into alert instances. Key, When, Title, Body,
// Open and Progress are template source.
type Rule struct {
	Name     string
	Over     string
	Key      string
	When     string
	Severity alert.Severity
	For      time.Duration
	Repeat   time.Duration
	TTL      time.Duration
	Title    string
	Body     string
	Open     string
	Progress string

	HasProgress bool

	keyDefaulted bool
}

// Quiet is a daily window that holds back pops of every severity outside
// Allow. From after To means the window crosses midnight.
type Quiet struct {
	From, To time.Duration
	Allow    []alert.Severity
}

// Defaults for attributes that a file leaves out.
const (
	DefaultEvery    = time.Minute
	DefaultTimeout  = 30 * time.Second
	DefaultFailures = 3
	DefaultTTL      = time.Hour
)

// Load reads and parses the file at path.
func Load(path string) (*Config, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Path = path
	return c, nil
}

// Parse reads a monitor document.
func Parse(src []byte) (*Config, error) {
	root, err := apidsl.ParseDOM(apidsl.StripXMLDecl(src))
	if err != nil {
		return nil, err
	}
	if root.Name() != "monitor" {
		return nil, fmt.Errorf("root element is <%s>, want <monitor>", root.Name())
	}
	if err := apidsl.CheckAttrs(root, "version"); err != nil {
		return nil, err
	}
	c := &Config{}
	names := set.New[string]()
	for _, n := range root.Children() {
		switch n.Name() {
		case "check":
			ch, err := parseCheck(n)
			if err != nil {
				return nil, err
			}
			if names.Contains(ch.Name) {
				return nil, fmt.Errorf("duplicate source name %q", ch.Name)
			}
			names.Add(ch.Name)
			c.Checks = append(c.Checks, ch)
		case "stream":
			st, err := parseStream(n)
			if err != nil {
				return nil, err
			}
			if names.Contains(st.Name) {
				return nil, fmt.Errorf("duplicate source name %q", st.Name)
			}
			names.Add(st.Name)
			c.Streams = append(c.Streams, st)
		case "quiet":
			q, err := parseQuiet(n)
			if err != nil {
				return nil, err
			}
			c.Quiet = append(c.Quiet, q)
		default:
			return nil, fmt.Errorf("<monitor>: unknown element <%s>", n.Name())
		}
	}
	return c, nil
}

func required(n *apidsl.Node, attr string) (string, error) {
	v := strings.TrimSpace(n.Attr(attr))
	if v == "" {
		return "", fmt.Errorf("<%s>: %s= is required", n.Name(), attr)
	}
	return v, nil
}

func duration(n *apidsl.Node, attr string, def time.Duration) (time.Duration, error) {
	if !n.HasAttr(attr) {
		return def, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(n.Attr(attr)))
	if err != nil {
		return 0, fmt.Errorf("<%s name=%q>: %s=: %w", n.Name(), n.Attr("name"), attr, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("<%s name=%q>: %s= must not be negative", n.Name(), n.Attr("name"), attr)
	}
	return d, nil
}

// runOf reads the command from run= or from a <run> child, never both. The
// child is api-dsl content, so it can hold <value name="env.X"/>.
func runOf(n *apidsl.Node) (string, error) {
	var elems []*apidsl.Node
	for _, c := range n.Children() {
		if c.Name() == "run" {
			elems = append(elems, c)
		}
	}
	switch {
	case len(elems) > 1:
		return "", fmt.Errorf("<%s name=%q>: <run> is set more than once", n.Name(), n.Attr("name"))
	case len(elems) == 1 && n.HasAttr("run"):
		return "", fmt.Errorf("<%s name=%q>: run= and <run> both set the command; keep one of them", n.Name(), n.Attr("name"))
	case len(elems) == 1:
		s, err := apidsl.CompileTextElem(elems[0])
		return strings.TrimSpace(s), err
	case n.HasAttr("run"):
		return strings.TrimSpace(n.Attr("run")), nil
	}
	return "", fmt.Errorf("<%s name=%q>: a command is required (run= or <run>)", n.Name(), n.Attr("name"))
}

func parseRules(n *apidsl.Node, stream bool) ([]*Rule, error) {
	var rules []*Rule
	names := set.New[string]()
	for _, c := range n.Children() {
		switch c.Name() {
		case "run":
			continue
		case "alert":
			r, err := parseRule(c, stream)
			if err != nil {
				return nil, fmt.Errorf("<%s name=%q>: %w", n.Name(), n.Attr("name"), err)
			}
			if names.Contains(r.Name) {
				return nil, fmt.Errorf("<%s name=%q>: duplicate alert name %q", n.Name(), n.Attr("name"), r.Name)
			}
			names.Add(r.Name)
			rules = append(rules, r)
		default:
			return nil, fmt.Errorf("<%s name=%q>: unknown element <%s>", n.Name(), n.Attr("name"), c.Name())
		}
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("<%s name=%q>: at least one <alert> is required", n.Name(), n.Attr("name"))
	}
	return rules, nil
}

func validDecode(d string, allowed ...string) error {
	for _, a := range allowed {
		if d == a {
			return nil
		}
	}
	return fmt.Errorf("decode=%q: want one of %s", d, strings.Join(allowed, ", "))
}

func parseCheck(n *apidsl.Node) (*Check, error) {
	if err := apidsl.CheckAttrs(n, "name", "run", "every", "timeout", "failures", "decode"); err != nil {
		return nil, err
	}
	name, err := required(n, "name")
	if err != nil {
		return nil, err
	}
	c := &Check{Name: name, Decode: DecodeJSON, Failures: DefaultFailures}
	if c.Run, err = runOf(n); err != nil {
		return nil, err
	}
	if c.Every, err = duration(n, "every", DefaultEvery); err != nil {
		return nil, err
	}
	if c.Every < time.Second {
		return nil, fmt.Errorf("<check name=%q>: every= must be at least 1s", name)
	}
	if c.Timeout, err = duration(n, "timeout", DefaultTimeout); err != nil {
		return nil, err
	}
	if n.HasAttr("failures") {
		f, err := strconv.Atoi(strings.TrimSpace(n.Attr("failures")))
		if err != nil || f < 1 {
			return nil, fmt.Errorf("<check name=%q>: failures= must be a whole number of at least 1", name)
		}
		c.Failures = f
	}
	if n.HasAttr("decode") {
		c.Decode = n.Attr("decode")
	}
	if err := validDecode(c.Decode, DecodeJSON, DecodeLines, DecodeExit); err != nil {
		return nil, fmt.Errorf("<check name=%q>: %w", name, err)
	}
	if c.Rules, err = parseRules(n, false); err != nil {
		return nil, err
	}
	return c, nil
}

func parseStream(n *apidsl.Node) (*Stream, error) {
	if err := apidsl.CheckAttrs(n, "name", "run", "decode"); err != nil {
		return nil, err
	}
	name, err := required(n, "name")
	if err != nil {
		return nil, err
	}
	s := &Stream{Name: name, Decode: DecodeNDJSON}
	if s.Run, err = runOf(n); err != nil {
		return nil, err
	}
	if n.HasAttr("decode") {
		s.Decode = n.Attr("decode")
	}
	if err := validDecode(s.Decode, DecodeNDJSON, DecodeText); err != nil {
		return nil, fmt.Errorf("<stream name=%q>: %w", name, err)
	}
	if s.Rules, err = parseRules(n, true); err != nil {
		return nil, err
	}
	return s, nil
}

// predicate turns when= into a template. Text with {{ is a template. Other
// text is a path into the item, and a missing path is false.
func predicate(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "{{") {
		return s
	}
	return "{{ truthy " + apidsl.DotPath(s) + " }}"
}

func parseRule(n *apidsl.Node, stream bool) (*Rule, error) {
	lifted, err := apidsl.LiftTemplates(n, "key", "when")
	if err != nil {
		return nil, err
	}
	n = lifted
	allowed := []string{"name", "over", "key", "when", "severity", "repeat"}
	if stream {
		allowed = append(allowed, "ttl")
	} else {
		allowed = append(allowed, "for")
	}
	if err := apidsl.CheckAttrs(n, allowed...); err != nil {
		return nil, err
	}
	r := &Rule{
		Name: strings.TrimSpace(n.Attr("name")),
		Over: strings.TrimSpace(n.Attr("over")),
		Key:  strings.TrimSpace(n.Attr("key")),
		When: predicate(n.Attr("when")),
	}
	if r.Name == "" {
		r.Name = "alert"
	}
	if strings.Contains(r.Name, "/") {
		return nil, fmt.Errorf("<alert name=%q>: name= must not contain /", r.Name)
	}
	if r.Name == HealthRule {
		return nil, fmt.Errorf("<alert name=%q>: the name is kept for the source health alert", r.Name)
	}
	if r.Key == "" {
		if r.Over != "" || stream {
			return nil, fmt.Errorf("<alert name=%q>: key= is required with over= and in a <stream>", r.Name)
		}
		r.Key = r.Name
		r.keyDefaulted = true
	}
	sev, err := required(n, "severity")
	if err != nil {
		return nil, fmt.Errorf("<alert name=%q>: %w", r.Name, err)
	}
	if r.Severity, err = alert.ParseSeverity(sev); err != nil {
		return nil, fmt.Errorf("<alert name=%q>: %w", r.Name, err)
	}
	if r.For, err = duration(n, "for", 0); err != nil {
		return nil, err
	}
	if r.Repeat, err = duration(n, "repeat", 0); err != nil {
		return nil, err
	}
	if r.TTL, err = duration(n, "ttl", DefaultTTL); err != nil {
		return nil, err
	}
	if !stream {
		r.TTL = 0
	}
	seen := set.New[string]()
	for _, c := range n.Children() {
		if seen.Contains(c.Name()) {
			return nil, fmt.Errorf("<alert name=%q>: <%s> is set more than once", r.Name, c.Name())
		}
		seen.Add(c.Name())
		s, err := apidsl.CompileTextElem(c)
		if err != nil {
			return nil, fmt.Errorf("<alert name=%q>: %w", r.Name, err)
		}
		s = strings.TrimSpace(s)
		switch c.Name() {
		case "title":
			r.Title = s
		case "body":
			r.Body = s
		case "open":
			r.Open = s
		case "progress":
			r.Progress, r.HasProgress = s, true
		default:
			return nil, fmt.Errorf("<alert name=%q>: unknown element <%s>", r.Name, c.Name())
		}
	}
	if r.Title == "" {
		return nil, fmt.Errorf("<alert name=%q>: <title> is required", r.Name)
	}
	return r, nil
}

func clock(s string) (time.Duration, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%q is not a HH:MM time", s)
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

func parseQuiet(n *apidsl.Node) (Quiet, error) {
	var q Quiet
	if err := apidsl.CheckAttrs(n, "from", "to", "allow"); err != nil {
		return q, err
	}
	from, err := required(n, "from")
	if err != nil {
		return q, err
	}
	to, err := required(n, "to")
	if err != nil {
		return q, err
	}
	if q.From, err = clock(from); err != nil {
		return q, fmt.Errorf("<quiet>: from=: %w", err)
	}
	if q.To, err = clock(to); err != nil {
		return q, fmt.Errorf("<quiet>: to=: %w", err)
	}
	if q.From == q.To {
		return q, errors.New("<quiet>: from= and to= must differ")
	}
	for _, f := range strings.FieldsFunc(n.Attr("allow"), func(r rune) bool { return r == ',' || r == ' ' }) {
		s, err := alert.ParseSeverity(f)
		if err != nil {
			return q, fmt.Errorf("<quiet>: allow=: %w", err)
		}
		q.Allow = append(q.Allow, s)
	}
	return q, nil
}

// Contains reports whether the local time of now falls in the window.
func (q Quiet) Contains(now time.Time) bool {
	y, m, d := now.Date()
	tod := now.Sub(time.Date(y, m, d, 0, 0, 0, 0, now.Location()))
	if q.From < q.To {
		return tod >= q.From && tod < q.To
	}
	return tod >= q.From || tod < q.To
}

// Muted is the engine's mute policy for these quiet windows.
func (c *Config) Muted(sev alert.Severity, now time.Time) bool {
	for _, q := range c.Quiet {
		if !q.Contains(now) {
			continue
		}
		allowed := false
		for _, a := range q.Allow {
			if a == sev {
				allowed = true
			}
		}
		if !allowed {
			return true
		}
	}
	return false
}

// Known reports whether a source and rule name exist in the config. The
// rule "health" always exists for a check.
func (c *Config) Known(source, rule string) bool {
	for _, ch := range c.Checks {
		if ch.Name != source {
			continue
		}
		if rule == HealthRule {
			return true
		}
		for _, r := range ch.Rules {
			if r.Name == rule {
				return true
			}
		}
	}
	for _, st := range c.Streams {
		if st.Name != source {
			continue
		}
		if rule == HealthRule {
			return true
		}
		for _, r := range st.Rules {
			if r.Name == rule {
				return true
			}
		}
	}
	return false
}

// HealthRule is the rule name of the alert that a failing source raises.
const HealthRule = "health"

// engine.go holds Rule.

package alert

import (
	"errors"
	"fmt"
	"github.com/wow-look-at-my/go-containers/set"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rule is the part of a configured alert that the engine needs.
type Rule struct {
	Name     string
	Severity Severity
	For      time.Duration
	Repeat   time.Duration
}

// Instance is one key that a rule found active in one observation.
type Instance struct {
	Key   string
	Title string
	Body  string
	URL   string
}

// RuleResult is the full set of active keys for one rule in one observation.
// A key that is absent resolves.
type RuleResult struct {
	Rule      Rule
	Instances []Instance
}

// EmitSpec is a pushed event. A pushed alert fires at once, and it stays
// until something resolves it, acks it, or its TTL runs out.
type EmitSpec struct {
	Source   string        `json:"source,omitempty"`
	Rule     string        `json:"rule,omitempty"`
	Key      string        `json:"key"`
	Severity Severity      `json:"severity"`
	Title    string        `json:"title"`
	Body     string        `json:"body,omitempty"`
	URL      string        `json:"url,omitempty"`
	Origin   string        `json:"origin,omitempty"`
	TTL      time.Duration `json:"ttl,omitempty"`
	Repeat   time.Duration `json:"repeat,omitempty"`
	Resolve  bool          `json:"resolve,omitempty"`
	Choices  []string      `json:"choices,omitempty"`
}

// ErrNotFound is returned when no alert matches an ID or a query.
var ErrNotFound = errors.New("no such alert")

// ErrBadChoice is returned for a choice list or an answer the engine rejects.
var ErrBadChoice = errors.New("bad choice")

// ErrAmbiguous is returned when a query matches more than one alert.
var ErrAmbiguous = errors.New("ambiguous alert")

// DefaultRetention is how long a resolved alert stays in memory.
const DefaultRetention = 24 * time.Hour

// Engine owns the set of alerts. All methods are safe for concurrent use. The
// sink runs with the engine lock held, so events reach it in order.
type Engine struct {
	mu          sync.Mutex
	alerts      map[string]*Alert
	sink        func(Event)
	muted       func(Severity, time.Time) bool
	pausedUntil time.Time
	retention   time.Duration
}

// New makes an engine. sink receives every event. muted reports whether a
// policy such as quiet hours holds back a pop of that severity at a time;
// nil means nothing is muted.
func New(sink func(Event), muted func(Severity, time.Time) bool) *Engine {
	if sink == nil {
		sink = func(Event) {}
	}
	if muted == nil {
		muted = func(Severity, time.Time) bool { return false }
	}
	return &Engine{
		alerts:    map[string]*Alert{},
		sink:      sink,
		muted:     muted,
		retention: DefaultRetention,
	}
}

// SetMuted replaces the mute policy, for a config reload.
func (e *Engine) SetMuted(muted func(Severity, time.Time) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if muted == nil {
		muted = func(Severity, time.Time) bool { return false }
	}
	e.muted = muted
}

// Load restores alerts from storage, with no events.
func (e *Engine) Load(alerts []Alert) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range alerts {
		a := alerts[i]
		e.alerts[a.ID] = &a
	}
}

func (e *Engine) send(kind EventKind, a *Alert, now time.Time, note string) {
	e.sink(Event{Kind: kind, Alert: *a, Time: now, Note: note})
}

func (e *Engine) canPop(a *Alert, now time.Time) bool {
	return a.State == Firing &&
		a.Severity >= Banner &&
		!a.Silenced(now) &&
		!now.Before(e.pausedUntil) &&
		!e.muted(a.Severity, now)
}

// notifyIfDue sends a notify event when the alert never popped, or when its
// repeat interval passed. A pop that a mute holds back stays due, so it
// arrives once the mute ends.
func (e *Engine) notifyIfDue(a *Alert, now time.Time) {
	if a.State != Firing || a.Severity < Banner {
		return
	}
	due := a.NotifiedAt.IsZero() || (a.Repeat > 0 && now.Sub(a.NotifiedAt) >= a.Repeat)
	if !due || !e.canPop(a, now) {
		return
	}
	a.NotifiedAt = now
	e.send(EvNotify, a, now, "")
}

func (e *Engine) fire(a *Alert, now time.Time) {
	a.State = Firing
	a.FiredAt = now
	e.send(EvUpdate, a, now, "fired")
	e.notifyIfDue(a, now)
}

func (e *Engine) resolve(a *Alert, now time.Time, note string) {
	a.State = Resolved
	a.ResolvedAt = now
	e.send(EvResolve, a, now, note)
}

func (e *Engine) remove(a *Alert, now time.Time) {
	delete(e.alerts, a.ID)
	e.send(EvRemove, a, now, "")
}

// fresh returns the live alert for id, or a new one when there is none or the
// one resolved.
func (e *Engine) fresh(id string, now time.Time) (*Alert, bool) {
	if a, ok := e.alerts[id]; ok && a.State != Resolved {
		return a, false
	}
	a := &Alert{ID: id, State: Pending, Since: now}
	e.alerts[id] = a
	return a, true
}

// setContent copies the display fields and reports whether any changed.
func setContent(a *Alert, sev Severity, title, body, url string) bool {
	changed := a.Severity != sev || a.Title != title || a.Body != body || a.URL != url
	a.Severity, a.Title, a.Body, a.URL = sev, title, body, url
	return changed
}

// ObserveCheck applies one successful run of a check. Each RuleResult holds
// the complete set of active keys for its rule. A rule that is not in
// results is left as it is.
func (e *Engine) ObserveCheck(source string, results []RuleResult, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, rr := range results {
		seen := set.New[string]()
		for _, in := range rr.Instances {
			id := MakeID(source, rr.Rule.Name, in.Key)
			seen.Add(id)
			a, isNew := e.fresh(id, now)
			a.Emitted = false
			a.Source, a.Rule, a.Key = source, rr.Rule.Name, in.Key
			a.For, a.Repeat = rr.Rule.For, rr.Rule.Repeat
			changed := setContent(a, rr.Rule.Severity, in.Title, in.Body, in.URL)
			if a.State == Pending {
				if now.Sub(a.Since) >= a.For {
					e.fire(a, now)
					continue
				}
				if isNew {
					e.send(EvUpdate, a, now, "pending")
				}
				continue
			}
			if changed {
				e.send(EvUpdate, a, now, "changed")
			}
			e.notifyIfDue(a, now)
		}
		for id, a := range e.alerts {
			if a.Source != source || a.Rule != rr.Rule.Name || seen.Contains(id) || a.Emitted {
				continue
			}
			switch a.State {
			case Pending:
				e.remove(a, now)
			case Firing, Acked:
				e.resolve(a, now, "condition cleared")
			}
		}
	}
}

// Reconcile resolves every check alert whose source and rule known rejects.
// A config reload calls it, so a deleted rule does not leave alerts behind.
// Pushed alerts are not touched.
func (e *Engine) Reconcile(known func(source, rule string) bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.alerts {
		if a.Emitted || known(a.Source, a.Rule) {
			continue
		}
		switch a.State {
		case Pending:
			e.remove(a, now)
		case Firing, Acked:
			e.resolve(a, now, "rule removed from config")
		}
	}
}

// Emit applies a pushed event and returns the alert as it now stands.
func (e *Engine) Emit(s EmitSpec, now time.Time) (Alert, error) {
	if s.Source == "" {
		s.Source = "emit"
	}
	if s.Rule == "" {
		s.Rule = "event"
	}
	if s.Key == "" {
		return Alert{}, errors.New("emit: key is required")
	}
	id := MakeID(s.Source, s.Rule, s.Key)
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.Resolve {
		a, ok := e.alerts[id]
		if !ok || a.State == Resolved {
			return Alert{}, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		e.resolve(a, now, "resolved by emit")
		return *a, nil
	}
	if s.Title == "" {
		return Alert{}, errors.New("emit: title is required")
	}
	if err := checkChoices(s.Choices); err != nil {
		return Alert{}, err
	}
	a, isNew := e.fresh(id, now)
	a.Emitted = true
	oldSev := a.Severity
	a.Source, a.Rule, a.Key, a.Origin, a.Repeat = s.Source, s.Rule, s.Key, s.Origin, s.Repeat
	changed := setContent(a, s.Severity, s.Title, s.Body, s.URL)
	if !slices.Equal(a.Choices, s.Choices) {
		a.Choices = slices.Clone(s.Choices)
		changed = true
	}
	a.ExpiresAt = time.Time{}
	if s.TTL > 0 {
		a.ExpiresAt = now.Add(s.TTL)
	}
	if isNew || a.State == Pending {
		e.fire(a, now)
		return *a, nil
	}
	if a.State == Firing && s.Severity > oldSev {
		a.NotifiedAt = time.Time{}
	}
	if changed {
		e.send(EvUpdate, a, now, "changed")
	}
	e.notifyIfDue(a, now)
	return *a, nil
}

func (e *Engine) live(id string) (*Alert, error) {
	a, ok := e.alerts[id]
	if !ok || a.State == Resolved {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return a, nil
}

// Ack marks a firing alert as seen. An ack holds until the alert resolves.
func (e *Engine) Ack(id string, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	if a.State == Firing {
		a.State = Acked
		a.AckedAt = now
		e.send(EvUpdate, a, now, "acked")
	}
	return *a, nil
}

// Silence holds back every pop of the alert until the given time.
func (e *Engine) Silence(id string, until, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	a.SilencedUntil = until
	e.send(EvUpdate, a, now, "silenced")
	return *a, nil
}

// Unsilence ends a silence early.
func (e *Engine) Unsilence(id string, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	a.SilencedUntil = time.Time{}
	e.send(EvUpdate, a, now, "unsilenced")
	e.notifyIfDue(a, now)
	return *a, nil
}

// Resolve closes an alert by hand. A check alert whose condition still
// holds fires again on the next run.
func (e *Engine) Resolve(id string, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	e.resolve(a, now, "resolved by hand")
	return *a, nil
}

// checkChoices rejects an empty choice and a choice that appears twice.
func checkChoices(choices []string) error {
	seen := set.New[string]()
	for _, c := range choices {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("%w: a choice is empty", ErrBadChoice)
		}
		if seen.Contains(c) {
			return fmt.Errorf("%w: %q appears twice", ErrBadChoice, c)
		}
		seen.Add(c)
	}
	return nil
}

// Answer records the choice a person picked and resolves the alert. The
// resolve event carries the answer to every client.
func (e *Engine) Answer(id, choice string, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	if len(a.Choices) == 0 {
		return Alert{}, fmt.Errorf("%w: %s takes no answer", ErrBadChoice, id)
	}
	if !slices.Contains(a.Choices, choice) {
		return Alert{}, fmt.Errorf("%w: %q is not one of %s", ErrBadChoice, choice, strings.Join(a.Choices, ", "))
	}
	a.Answer = choice
	e.resolve(a, now, "answered: "+choice)
	return *a, nil
}

// Pause holds back every pop until the given time. A zero time resumes.
func (e *Engine) Pause(until, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pausedUntil = until
	if until.IsZero() || !now.Before(until) {
		for _, a := range e.alerts {
			e.notifyIfDue(a, now)
		}
	}
}

// PausedUntil returns the end of the current pause, or the zero time.
func (e *Engine) PausedUntil(now time.Time) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	if now.Before(e.pausedUntil) {
		return e.pausedUntil
	}
	return time.Time{}
}

// Tick runs the time-driven transitions: TTL expiry, silence end, repeats,
// pops that a mute held back, and removal of old resolved alerts.
func (e *Engine) Tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.alerts {
		if a.State == Resolved {
			if now.Sub(a.ResolvedAt) >= e.retention {
				e.remove(a, now)
			}
			continue
		}
		if !a.ExpiresAt.IsZero() && !now.Before(a.ExpiresAt) {
			e.resolve(a, now, "expired")
			continue
		}
		if !a.SilencedUntil.IsZero() && !a.Silenced(now) {
			a.SilencedUntil = time.Time{}
			e.send(EvUpdate, a, now, "silence ended")
		}
		e.notifyIfDue(a, now)
	}
}

// Snapshot returns a copy of every alert in memory, loudest first.
func (e *Engine) Snapshot() []Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Alert, 0, len(e.alerts))
	for _, a := range e.alerts {
		out = append(out, *a)
	}
	Sort(out)
	return out
}

// Sort orders alerts: active before others, then loudest, then newest.
func Sort(as []Alert) {
	rank := func(s State) int {
		switch s {
		case Firing:
			return 0
		case Acked:
			return 1
		case Pending:
			return 2
		}
		return 3
	}
	sort.SliceStable(as, func(i, j int) bool {
		a, b := as[i], as[j]
		if rank(a.State) != rank(b.State) {
			return rank(a.State) < rank(b.State)
		}
		if a.Severity != b.Severity {
			return a.Severity > b.Severity
		}
		if !a.Since.Equal(b.Since) {
			return a.Since.After(b.Since)
		}
		return a.ID < b.ID
	})
}

// Find resolves a query to one alert ID: an exact ID first, then a unique
// prefix, then a unique substring. Resolved alerts match only by exact ID.
func (e *Engine) Find(q string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.alerts[q]; ok {
		return q, nil
	}
	for _, match := range []func(string) bool{
		func(id string) bool { return strings.HasPrefix(id, q) },
		func(id string) bool { return strings.Contains(id, q) },
	} {
		var hits []string
		for id, a := range e.alerts {
			if a.State != Resolved && match(id) {
				hits = append(hits, id)
			}
		}
		sort.Strings(hits)
		switch {
		case len(hits) == 1:
			return hits[0], nil
		case len(hits) > 1:
			return "", fmt.Errorf("%w: %q matches %d alerts: %s", ErrAmbiguous, q, len(hits), strings.Join(hits, ", "))
		}
	}
	return "", fmt.Errorf("%w: %q", ErrNotFound, q)
}

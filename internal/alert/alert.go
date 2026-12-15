// Package alert holds the alert model and the engine that moves alerts
// through their states. The engine has no I/O: it reports every change to a
// sink, and the caller supplies the clock.
package alert

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Severity orders how loud an alert is.
type Severity int

const (
	// Log records the alert in history only.
	Log Severity = iota
	// Badge changes the tray icon and menu. It shows no pop-up.
	Badge
	// Banner shows a normal-urgency desktop notification.
	Banner
	// Page shows a critical-urgency notification that stays until dismissed.
	Page
)

var severityNames = []string{"log", "badge", "banner", "page"}

func (s Severity) String() string {
	if s < Log || s > Page {
		return fmt.Sprintf("severity(%d)", int(s))
	}
	return severityNames[s]
}

// ParseSeverity reads a severity name. An unknown name is an error.
func ParseSeverity(s string) (Severity, error) {
	for i, n := range severityNames {
		if strings.EqualFold(strings.TrimSpace(s), n) {
			return Severity(i), nil
		}
	}
	return 0, fmt.Errorf("unknown severity %q (want one of %s)", s, strings.Join(severityNames, ", "))
}

func (s Severity) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

func (s *Severity) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return err
	}
	v, err := ParseSeverity(str)
	if err != nil {
		return err
	}
	*s = v
	return nil
}

// State is where an alert is in its lifecycle.
type State string

const (
	Pending  State = "pending"
	Firing   State = "firing"
	Acked    State = "acked"
	Resolved State = "resolved"
)

// Alert is one keyed condition. The ID is stable across observations, so a
// condition that stays true is one alert and not a stream of messages.
type Alert struct {
	ID       string   `json:"id"`
	Source   string   `json:"source"`
	Rule     string   `json:"rule"`
	Key      string   `json:"key"`
	Severity Severity `json:"severity"`
	Title    string   `json:"title"`
	Body     string   `json:"body,omitempty"`
	URL      string   `json:"url,omitempty"`
	Origin   string   `json:"origin,omitempty"`
	Emitted  bool     `json:"emitted,omitempty"`
	State    State    `json:"state"`

	// Choices are the answers a tray offers. Answer is the one that was picked.
	Choices []string `json:"choices,omitempty"`
	Answer  string   `json:"answer,omitempty"`

	// Progress marks the alert as work. A tray lists it apart from the alerts, with a bar while it runs, until it resolves.
	Progress *Progress `json:"progress,omitempty"`

	// Show is how long the notification of the alert stays on the screen. Zero is the default of its kind.
	Show time.Duration `json:"show,omitempty"`

	Since         time.Time `json:"since"`
	FiredAt       time.Time `json:"fired_at,omitzero"`
	NotifiedAt    time.Time `json:"notified_at,omitzero"`
	AckedAt       time.Time `json:"acked_at,omitzero"`
	SilencedUntil time.Time `json:"silenced_until,omitzero"`
	ResolvedAt    time.Time `json:"resolved_at,omitzero"`
	ExpiresAt     time.Time `json:"expires_at,omitzero"`

	For    time.Duration `json:"for,omitempty"`
	Repeat time.Duration `json:"repeat,omitempty"`
}

// Silenced reports whether a silence covers the alert at now.
func (a *Alert) Silenced(now time.Time) bool { return now.Before(a.SilencedUntil) }

// Active reports whether the alert counts toward the tray: firing or acked.
func (a *Alert) Active() bool { return a.State == Firing || a.State == Acked }

// MakeID joins the parts of an alert ID.
func MakeID(source, rule, key string) string { return source + "/" + rule + "/" + key }

// EventKind names what happened to an alert.
type EventKind string

const (
	// EvUpdate: the alert changed. Every client redraws it.
	EvUpdate EventKind = "update"
	// EvNotify: the alert must pop a desktop notification now.
	EvNotify EventKind = "notify"
	// EvResolve: the alert resolved. Clients retract its notification.
	EvResolve EventKind = "resolve"
	// EvRemove: the alert left memory. Clients drop it from the menu.
	EvRemove EventKind = "remove"
)

// Event is one change the engine reports to its sink.
type Event struct {
	Kind  EventKind `json:"kind"`
	Alert Alert     `json:"alert"`
	Time  time.Time `json:"time"`
	Note  string    `json:"note,omitempty"`
}

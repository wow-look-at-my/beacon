// Package notify shows desktop notifications for alerts and reports the
// buttons the user clicks on them.
package notify

import (
	"fmt"
	"log/slog"
	"runtime"

	"github.com/wow-look-at-my/beacon/internal/alert"
)

// Action names a button on a notification.
const (
	ActionAck     = "ack"
	ActionOpen    = "open"
	ActionDefault = "default"
)

// ChoicePrefix starts the action name of a click on one of the alert's choices.
const ChoicePrefix = "choice:"

// Action is one click on a notification.
type Action struct {
	AlertID string
	Name    string
}

// Notifier shows and retracts notifications.
type Notifier interface {
	// Show pops a notification for the alert, or replaces the one it has.
	Show(a alert.Alert) error
	// Retract removes the alert's notification, if it has one.
	Retract(alertID string) error
	// Actions delivers the clicks. A backend with no buttons never sends.
	Actions() <-chan Action
	// Describe says which backend runs and what it cannot do.
	Describe() string
	Close() error
}

// Updater is a Notifier that redraws a notification in place. The tray sends
// it each change of an alert that is on screen.
type Updater interface {
	Update(a alert.Alert) error
}

// SelfTimer is a Notifier that takes down the notification of an alert with a show time by itself.
type SelfTimer interface {
	SelfTimed(a alert.Alert) bool
}

// The kinds of notifier that New takes.
const (
	KindAuto   = "auto"
	KindOwn    = "own"
	KindSystem = "system"
)

// New makes the notifier of one kind. KindAuto is beacon's own cards where
// it can draw them, and the notifications of the system elsewhere.
func New(kind string) (Notifier, error) {
	switch kind {
	case KindSystem:
		return newSystem()
	case KindOwn:
		if runtime.GOOS != "linux" {
			return nil, fmt.Errorf("beacon draws its own cards on Linux only; use --notifier %s on %s", KindSystem, runtime.GOOS)
		}
		return newOwn()
	case KindAuto, "":
		if runtime.GOOS != "linux" {
			return newSystem()
		}
		n, err := newOwn()
		if err == nil {
			return n, nil
		}
		slog.Warn("beacon cannot draw its own cards; it uses the system notifications", "err", err)
		return newSystem()
	}
	return nil, fmt.Errorf("unknown notifier %q (want %s, %s or %s)", kind, KindAuto, KindOwn, KindSystem)
}

// newSystem picks the backend of the host this process runs on. One binary
// runs on Linux and macOS, so the choice is made at run time and not by a
// build tag.
func newSystem() (Notifier, error) {
	switch runtime.GOOS {
	case "linux":
		return newDBus()
	case "darwin":
		return newMac()
	}
	return nil, fmt.Errorf("desktop notifications are not supported on %s", runtime.GOOS)
}

// AppName is the application name that notifications carry.
const AppName = "beacon"

// Package notify shows desktop notifications for alerts and reports the
// buttons the user clicks on them.
package notify

import (
	"fmt"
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

// New picks the backend for the host this process runs on. One binary runs on
// Linux and macOS, so the choice is made at run time and not by a build tag.
func New() (Notifier, error) {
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

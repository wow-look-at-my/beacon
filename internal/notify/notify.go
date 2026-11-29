// Package notify shows desktop notifications for alerts and reports the
// buttons the user clicks on them.
package notify

import (
	"github.com/wow-look-at-my/tray-tool/internal/alert"
)

// Action names a button on a notification.
const (
	ActionAck     = "ack"
	ActionOpen    = "open"
	ActionDefault = "default"
)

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

// AppName is the application name that notifications carry.
const AppName = "beacon"

// dbus.go holds urgencyLow.

package notify

import (
	"fmt"
	"html"
	"math"
	"slices"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

const (
	dbusName  = "org.freedesktop.Notifications"
	dbusPath  = "/org/freedesktop/Notifications"
	dbusIface = "org.freedesktop.Notifications"
)

// Freedesktop urgency levels. GNOME shows critical ones during Do Not
// Disturb and keeps them until the user acts.
const (
	urgencyLow      byte = 0
	urgencyNormal   byte = 1
	urgencyCritical byte = 2
)

type dbusNotifier struct {
	conn    *dbus.Conn
	obj     dbus.BusObject
	caps    []string
	actions chan Action

	mu      sync.Mutex
	byAlert map[string]uint32
	byID    map[uint32]string
}

// newDBus connects to the session bus notification server.
func newDBus() (Notifier, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connect to the D-Bus session bus: %w", err)
	}
	n := &dbusNotifier{
		conn:    conn,
		obj:     conn.Object(dbusName, dbusPath),
		actions: make(chan Action, 32),
		byAlert: map[string]uint32{},
		byID:    map[uint32]string{},
	}
	if err := n.obj.Call(dbusIface+".GetCapabilities", 0).Store(&n.caps); err != nil {
		conn.Close()
		return nil, fmt.Errorf("no notification server on the session bus: %w", err)
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(dbusIface), dbus.WithMatchObjectPath(dbusPath)); err != nil {
		conn.Close()
		return nil, err
	}
	sig := make(chan *dbus.Signal, 32)
	conn.Signal(sig)
	go n.listen(sig)
	return n, nil
}

func (n *dbusNotifier) Describe() string {
	if !slices.Contains(n.caps, "actions") {
		return "freedesktop notifications over D-Bus; this server shows no buttons, so ack from the tray menu"
	}
	return "freedesktop notifications over D-Bus"
}

func (n *dbusNotifier) Actions() <-chan Action { return n.actions }

func (n *dbusNotifier) listen(sig chan *dbus.Signal) {
	for s := range sig {
		switch s.Name {
		case dbusIface + ".ActionInvoked":
			if len(s.Body) < 2 {
				continue
			}
			id, _ := s.Body[0].(uint32)
			key, _ := s.Body[1].(string)
			n.mu.Lock()
			alertID, ok := n.byID[id]
			n.mu.Unlock()
			if ok {
				n.actions <- Action{AlertID: alertID, Name: key}
			}
		case dbusIface + ".NotificationClosed":
			if len(s.Body) < 1 {
				continue
			}
			id, _ := s.Body[0].(uint32)
			n.mu.Lock()
			if alertID, ok := n.byID[id]; ok {
				delete(n.byID, id)
				delete(n.byAlert, alertID)
			}
			n.mu.Unlock()
		}
	}
}

func urgency(s alert.Severity) byte {
	switch s {
	case alert.Page:
		return urgencyCritical
	case alert.Banner:
		return urgencyNormal
	}
	return urgencyLow
}

func (n *dbusNotifier) Show(a alert.Alert) error {
	n.mu.Lock()
	replaces := n.byAlert[a.ID]
	n.mu.Unlock()

	actions := []string{ActionDefault, "Open"}
	if a.URL != "" {
		actions = append(actions, ActionOpen, "Open link")
	}
	// A question shows its choices in place of Ack. An ack does not answer it.
	if len(a.Choices) == 0 {
		actions = append(actions, ActionAck, "Ack")
	}
	for _, c := range a.Choices {
		actions = append(actions, ChoicePrefix+c, c)
	}
	hints := map[string]dbus.Variant{
		"urgency":       dbus.MakeVariant(urgency(a.Severity)),
		"desktop-entry": dbus.MakeVariant(AppName),
	}
	if a.Severity == alert.Page {
		hints["resident"] = dbus.MakeVariant(true)
	}
	// Some servers draw this hint as a bar. The others ignore it.
	if a.Progress != nil {
		if pct, ok := a.Progress.Percent(); ok {
			hints["value"] = dbus.MakeVariant(int32(pct))
		}
	}
	body := a.Body
	if slices.Contains(n.caps, "body-markup") {
		body = html.EscapeString(body)
	}
	timeout := int32(-1)
	switch {
	case a.Show > 0:
		timeout = int32(min(a.Show.Milliseconds(), math.MaxInt32))
	case a.Severity == alert.Page:
		timeout = 0
	}
	var id uint32
	err := n.obj.Call(dbusIface+".Notify", 0, AppName, replaces, "dialog-warning", a.Title, body, actions, hints, timeout).Store(&id)
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	n.mu.Lock()
	if replaces != 0 && replaces != id {
		delete(n.byID, replaces)
	}
	n.byAlert[a.ID] = id
	n.byID[id] = a.ID
	n.mu.Unlock()
	return nil
}

func (n *dbusNotifier) Retract(alertID string) error {
	n.mu.Lock()
	id, ok := n.byAlert[alertID]
	delete(n.byAlert, alertID)
	delete(n.byID, id)
	n.mu.Unlock()
	if !ok {
		return nil
	}
	if err := n.obj.Call(dbusIface+".CloseNotification", 0, id).Err; err != nil {
		return fmt.Errorf("close notification: %w", err)
	}
	return nil
}

func (n *dbusNotifier) Close() error { return n.conn.Close() }

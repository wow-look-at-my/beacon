//go:build linux

// host_linux.go holds CheckHost.

package tray

import (
	"fmt"

	"github.com/godbus/dbus/v5"
)

const watcherName = "org.kde.StatusNotifierWatcher"

// CheckHost reports why no tray icon can show, or nil when a
// StatusNotifierItem host owns the watcher name on the session bus. Without
// one the icon is never drawn, and the systray library only logs that.
func CheckHost() error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("connect to the D-Bus session bus: %w", err)
	}
	defer conn.Close()
	var has bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, watcherName).Store(&has); err != nil {
		return err
	}
	if !has {
		return fmt.Errorf("no tray host owns %s, so the icon cannot show. On GNOME, enable the AppIndicator extension: gnome-extensions enable ubuntu-appindicators@ubuntu.com", watcherName)
	}
	return nil
}

// Package paths gives the default locations of beacon's files on Linux and
// macOS. Each has an environment override.
package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	return h
}

// ConfigDir holds the monitor file and the token.
func ConfigDir() string {
	if d := os.Getenv("BEACON_CONFIG_DIR"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(home(), ".config")
	}
	return filepath.Join(d, "beacon")
}

// StateDir holds the state database.
func StateDir() string {
	if d := os.Getenv("BEACON_STATE_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "darwin" {
		return ConfigDir()
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "beacon")
	}
	return filepath.Join(home(), ".local", "state", "beacon")
}

// ConfigFile is the monitor file.
func ConfigFile() string {
	if f := os.Getenv("BEACON_CONFIG"); f != "" {
		return f
	}
	return filepath.Join(ConfigDir(), "monitor.xml")
}

// StateFile is the SQLite database.
func StateFile() string { return filepath.Join(StateDir(), "state.db") }

// TokenFile holds the bearer token for TCP clients.
func TokenFile() string { return filepath.Join(ConfigDir(), "token") }

// IPCName is the go-ipc name that the daemon listens on. The name holds the
// user ID, because every user of a host shares one name space.
func IPCName() string {
	if s := os.Getenv("BEACON_IPC"); s != "" {
		return s
	}
	return fmt.Sprintf("beacon-%d", os.Getuid())
}

// TrayLock is the file that keeps a user to one tray.
func TrayLock() string {
	dir := os.TempDir()
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" && runtime.GOOS != "darwin" {
		dir = d
	}
	return filepath.Join(dir, fmt.Sprintf("beacon-tray-%d.lock", os.Getuid()))
}

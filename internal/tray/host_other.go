//go:build !linux

// host_other.go holds CheckHost.

package tray

// CheckHost always passes: the macOS menu bar needs no separate host.
func CheckHost() error { return nil }

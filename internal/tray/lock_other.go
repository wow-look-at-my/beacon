//go:build !unix

// lock_other.go holds Lock.

package tray

import (
	"errors"
	"time"
)

// Lock fails: beacon supports Linux and macOS.
func Lock(string) (func(), error) { return nil, errors.New("tray: unsupported platform") }

// Take fails: beacon supports Linux and macOS.
func Take(string, time.Duration) (func(), error) {
	return nil, errors.New("tray: unsupported platform")
}

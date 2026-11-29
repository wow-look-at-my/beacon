//go:build !unix

// lock_other.go holds Lock.

package tray

import "errors"

// Lock fails: beacon supports Linux and macOS.
func Lock(string) (func(), error) { return nil, errors.New("tray: unsupported platform") }

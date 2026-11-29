//go:build unix

// lock_unix.go holds Lock.

package tray

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Lock takes an exclusive lock on path, so a second tray of the same user
// stops at once instead of showing a second icon.
func Lock(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another beacon tray is already running (lock %s)", path)
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

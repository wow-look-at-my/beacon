//go:build !linux && !darwin

// other.go holds New.

package notify

import (
	"fmt"
	"runtime"
)

// New fails: beacon supports Linux and macOS desktops.
func New() (Notifier, error) {
	return nil, fmt.Errorf("desktop notifications are not supported on %s", runtime.GOOS)
}

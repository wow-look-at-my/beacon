// ui.go picks the tray backend for the host at run time.

package tray

import (
	"fmt"
	"runtime"
	"sync"
)

var (
	quitMu sync.Mutex
	quitFn func()
)

// AppKit accepts its event loop only on the main thread.
func init() { runtime.LockOSThread() }

func setQuit(f func()) {
	quitMu.Lock()
	quitFn = f
	quitMu.Unlock()
}

// RunUI shows the tray icon and blocks until Quit. start runs once the icon
// exists. One binary runs on Linux and macOS, so the backend is chosen from
// the host and not by a build tag.
func RunUI(start func(ui UI)) error {
	switch runtime.GOOS {
	case "linux":
		return runSystray(start)
	case "darwin":
		return runMenuBar(start)
	}
	return fmt.Errorf("the tray is not supported on %s", runtime.GOOS)
}

// Quit removes the tray icon and makes RunUI return.
func Quit() {
	quitMu.Lock()
	f := quitFn
	quitMu.Unlock()
	if f != nil {
		f()
	}
}

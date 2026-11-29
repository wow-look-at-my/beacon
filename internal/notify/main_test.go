package notify

import (
	"os"
	"runtime"
	"testing"

	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

// The main goroutine stays on the main thread, where AppKit runs its loop.
func init() { runtime.LockOSThread() }

// TestMain runs the tests on other threads. On a macOS host the main thread
// runs the AppKit event loop, as it does in `beacon tray`: the notification
// center reports to its delegate there.
func TestMain(m *testing.M) {
	go func() { os.Exit(m.Run()) }()
	if runtime.GOOS == "darwin" && objc.Load() == nil {
		app := objc.Send(objc.Class("NSApplication"), "sharedApplication")
		objc.Send(app, "setActivationPolicy:", 1)
		_ = objc.SendLoop(app, "run")
	}
	select {}
}

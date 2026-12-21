package popup

import (
	"os"
	"runtime"
	"testing"

	"github.com/wow-look-at-my/beacon/internal/objc"
)

// fakeHost is the in-memory Objective-C runtime, or nil on a macOS host.
var fakeHost *objc.FakeHost

// The main goroutine stays on the main thread, where AppKit runs its loop.
func init() { runtime.LockOSThread() }

// TestMain runs the tests on other threads. On a macOS host the main thread
// runs the AppKit event loop, as it does in `beacon tray`. A window call
// from a test goes there through the main queue.
func TestMain(m *testing.M) {
	if runtime.GOOS != "darwin" {
		fakeHost = objc.NewFakeHost()
		// No caller is the main thread, so every window call takes the path through the main queue.
		fakeHost.SetMainThread(false)
		objc.UseHost(fakeHost)
	}
	go func() { os.Exit(m.Run()) }()
	if runtime.GOOS == "darwin" && objc.Load() == nil {
		app := objc.Send(objc.Class("NSApplication"), "sharedApplication")
		objc.Send(app, "setActivationPolicy:", 1)
		_ = objc.SendLoop(app, "run")
	}
	select {}
}

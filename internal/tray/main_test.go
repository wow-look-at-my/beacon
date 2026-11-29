package tray

import (
	"os"
	"runtime"
	"testing"

	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

// mainThread carries work to the main thread.
var mainThread = make(chan func(), 1)

func TestMain(m *testing.M) {
	// Off a Mac, the menu bar tests run on the in-memory runtime.
	if runtime.GOOS != "darwin" {
		objc.UseHost(objc.NewFakeHost())
	}
	go func() { os.Exit(m.Run()) }()
	for f := range mainThread {
		f()
	}
}

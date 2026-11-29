package tray

import (
	"os"
	"testing"
)

// mainThread carries work to the main thread.
var mainThread = make(chan func(), 1)

func TestMain(m *testing.M) {
	go func() { os.Exit(m.Run()) }()
	for f := range mainThread {
		f()
	}
}

package tray

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/wow-look-at-my/beacon/internal/objc"
)

// mainThread carries work to the main thread.
var mainThread = make(chan func(), 1)

// holdLockEnv names a lock file.
const holdLockEnv = "BEACON_TEST_HOLD_LOCK"

func TestMain(m *testing.M) {
	if p := os.Getenv(holdLockEnv); p != "" {
		if _, err := Lock(p); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println("locked")
		time.Sleep(time.Minute)
		os.Exit(1)
	}
	// Off a Mac, the menu bar tests run on the in-memory runtime.
	if runtime.GOOS != "darwin" {
		objc.UseHost(objc.NewFakeHost())
	}
	go func() { os.Exit(m.Run()) }()
	for f := range mainThread {
		f()
	}
}

//go:build unix

package tray

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTakeAFreeLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tray.lock")
	release, err := Take(p, time.Second)
	require.NoError(t, err)
	_, err = Lock(p)
	require.ErrorContains(t, err, "already running")
	release()
}

func TestTakeStopsTheTrayThatHoldsTheLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tray.lock")
	// TestMain holds the lock in a second process, as a running tray does.
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), holdLockEnv+"="+p)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	exited := make(chan error, 1)
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	go func() { exited <- cmd.Wait() }()
	require.NoError(t, err)
	require.Equal(t, "locked\n", line)

	_, err = Lock(p)
	require.ErrorContains(t, err, "already running")

	release, err := Take(p, 10*time.Second)
	if runtime.GOOS != "linux" {
		require.ErrorContains(t, err, "cannot find the tray")
		return
	}
	require.NoError(t, err)
	defer release()
	select {
	case err := <-exited:
		exited <- err
		assert.ErrorContains(t, err, "terminated", "the old tray gets SIGTERM")
	case <-time.After(5 * time.Second):
		t.Fatal("the old tray still runs")
	}
}

func TestTakeDoesNotStopItsOwnProcess(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tray.lock")
	release, err := Lock(p)
	require.NoError(t, err)
	defer release()
	_, err = Take(p, time.Second)
	require.ErrorContains(t, err, "cannot find the tray")
}

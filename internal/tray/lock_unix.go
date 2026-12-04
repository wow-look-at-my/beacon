//go:build unix

// lock_unix.go holds Lock.

package tray

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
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
			return nil, fmt.Errorf("%w (lock %s)", errHeld, path)
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// errHeld is the failure of Lock when a tray holds the lock.
var errHeld = errors.New("another beacon tray is already running")

// takePoll is the fixed wait between tries for the lock.
const takePoll = 100 * time.Millisecond

// Take takes the lock on path. A tray that holds it gets SIGTERM, and Take
// waits up to wait for the lock to come free.
func Take(path string, wait time.Duration) (release func(), err error) {
	deadline := time.Now().Add(wait)
	pid := 0
	for {
		if release, err = Lock(path); !errors.Is(err, errHeld) {
			return release, err
		}
		if pid == 0 {
			if pid, err = holder(path); err != nil {
				return nil, err
			}
			if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
				return nil, fmt.Errorf("stop the running tray (pid %d): %w", pid, err)
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the running tray (pid %d) did not stop in %s", pid, wait)
		}
		time.Sleep(takePoll)
	}
}

// holder finds the process that holds the flock on path. The kernel lists
// each flock in /proc/locks by inode. An inode number is unique only inside
// one filesystem, so an open descriptor on path must confirm the match.
func holder(path string) (int, error) {
	fail := func(why string) (int, error) {
		return 0, fmt.Errorf("cannot find the tray that holds %s: %s", path, why)
	}
	if runtime.GOOS != "linux" {
		return fail("this host has no /proc/locks; stop the tray by hand")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fail(err.Error())
	}
	var st syscall.Stat_t
	if err := syscall.Stat(real, &st); err != nil {
		return fail(err.Error())
	}
	locks, err := os.ReadFile("/proc/locks")
	if err != nil {
		return fail(err.Error())
	}
	inode := ":" + strconv.FormatUint(uint64(st.Ino), 10)
	for _, line := range strings.Split(string(locks), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[1] != "FLOCK" || !strings.HasSuffix(f[5], inode) {
			continue
		}
		pid, err := strconv.Atoi(f[4])
		if err != nil || pid <= 0 || pid == os.Getpid() || !hasOpen(pid, real) {
			continue
		}
		return pid, nil
	}
	return fail("no other process holds it open")
}

func hasOpen(pid int, path string) bool {
	dir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, fd := range fds {
		if target, err := os.Readlink(filepath.Join(dir, fd.Name())); err == nil && target == path {
			return true
		}
	}
	return false
}

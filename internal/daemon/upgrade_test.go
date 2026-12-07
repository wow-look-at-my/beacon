package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
)

// newBinary writes a file in dir and returns its path. Each file gets a time
// of its own, so a write over the same inode still differs.
func newBinary(t *testing.T, dir, name, body string, mtime time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(body), 0o755))
	require.NoError(t, os.Chtimes(p, mtime, mtime))
	return p
}

// TestBinaryWatchFindsAHomebrewUpgrade lays out a Cellar link, then moves it
// to a new version as brew upgrade does.
func TestBinaryWatchFindsAHomebrewUpgrade(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Unix(1_700_000_000, 0)
	old := newBinary(t, dir, "beacon-1", "v1", t0)
	link := filepath.Join(dir, "beacon")
	require.NoError(t, os.Symlink(old, link))
	running, err := os.Stat(old)
	require.NoError(t, err)
	w := &binaryWatch{path: link, running: running}

	state, _ := w.look()
	assert.Equal(t, lookRunning, state)

	// brew unlinks the version before it links the new one.
	require.NoError(t, os.Remove(link))
	state, _ = w.look()
	assert.Equal(t, lookMissing, state, "a link that is gone in the middle of an upgrade is no upgrade")

	newer := newBinary(t, dir, "beacon-2", "v2", t0.Add(time.Hour))
	require.NoError(t, os.Symlink(newer, link))
	state, _ = w.look()
	assert.Equal(t, lookChanging, state, "the first look at a new file waits for a second")
	state, cur := w.look()
	assert.Equal(t, lookNew, state)
	want, err := os.Stat(newer)
	require.NoError(t, err)
	assert.True(t, os.SameFile(want, cur))
}

// script writes a shell script in dir that runs body.
func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	return p
}

// relink points link at target, as brew link does.
func relink(t *testing.T, target, link string) {
	t.Helper()
	tmp := link + ".tmp"
	require.NoError(t, os.Symlink(target, tmp))
	require.NoError(t, os.Rename(tmp, link))
}

func upgradeAlert(d *Daemon) (alert.Alert, bool) {
	for _, a := range d.Eng.Snapshot() {
		if a.ID == alert.MakeID(upgradeSpec.Source, upgradeSpec.Rule, upgradeSpec.Key) {
			return a, true
		}
	}
	return alert.Alert{}, false
}

// stream follows c's event stream into a channel of event names.
func stream(ctx context.Context, c *client.Client) (names chan string, ended chan error) {
	names, ended = make(chan string, 256), make(chan error, 1)
	go func() { ended <- c.Events(ctx, func(n string, _ []byte) { names <- n }) }()
	return names, ended
}

// popsOn pushes fresh alerts through c until one pops on names. That proves
// the stream reaches the daemon that took the push.
func popsOn(t *testing.T, c *client.Client, names chan string, prefix string) bool {
	t.Helper()
	for n := range 50 {
		_, err := c.Emit(context.Background(), alert.EmitSpec{Key: fmt.Sprintf("%s-%d", prefix, n), Title: "after the upgrade", Severity: alert.Banner})
		require.NoError(t, err)
		if saw(names, string(alert.EvNotify), 200*time.Millisecond) {
			return true
		}
	}
	return false
}

// TestUpgradeInPlace runs the whole upgrade through Run. A broken build comes
// first, then the version that runs again, then a good build. The fake exec
// starts the next daemon in this process, from the environment of the exec.
func TestUpgradeInPlace(t *testing.T) {
	dir := t.TempDir()
	running := script(t, dir, "beacon-1", "exit 0")
	link := filepath.Join(dir, "beacon")
	relink(t, running, link)
	addr := freePort(t)
	opts := Options{
		StatePath: filepath.Join(dir, "s.db"), ConfigPath: filepath.Join(dir, "m.xml"), IPCName: "bcn-up-" + filepath.Base(dir),
		Listen: addr, Token: "secret",
		Exe: link, Running: running, Args: []string{"daemon", "--listen", addr}, UpgradePoll: 10 * time.Millisecond,
	}
	d, err := New(opts)
	require.NoError(t, err)

	next := opts
	next.Exe = ""
	nextCtx, stopNext := context.WithCancel(context.Background())
	nextDone := make(chan error, 1)
	execs := make(chan []string, 1)
	d.execve = func(argv0 string, argv, env []string) error {
		assert.Equal(t, "/bin/sh", argv0)
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, ListenFDEnv+"="); ok {
				os.Setenv(ListenFDEnv, v)
			}
		}
		n, err := New(next)
		if err != nil {
			return err
		}
		go func() { nextDone <- n.Run(nextCtx) }()
		execs <- argv
		return errors.New("fake exec")
	}
	t.Cleanup(func() {
		os.Unsetenv(ListenFDEnv)
		stopNext()
		select {
		case <-nextDone:
		case <-time.After(10 * time.Second):
		}
	})
	done := make(chan error, 1)
	go func() { done <- d.Run(context.Background()) }()

	local, err := client.New("ipc:"+opts.IPCName, "")
	require.NoError(t, err)
	remote, err := client.New("http://"+addr, "secret")
	require.NoError(t, err)
	require.Eventually(t, func() bool { _, err := remote.State(context.Background()); return err == nil }, 10*time.Second, 10*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	localNames, localEnded := stream(ctx, local)
	remoteNames, remoteEnded := stream(ctx, remote)
	require.True(t, saw(localNames, "snapshot", 10*time.Second))
	require.True(t, saw(remoteNames, "snapshot", 10*time.Second))

	relink(t, script(t, dir, "beacon-2", "echo this build is broken >&2; exit 3"), link)
	require.Eventually(t, func() bool { a, ok := upgradeAlert(d); return ok && a.State == alert.Firing }, 10*time.Second, 10*time.Millisecond)
	a, _ := upgradeAlert(d)
	assert.Contains(t, a.Body, "this build is broken")

	relink(t, running, link)
	require.Eventually(t, func() bool { a, _ := upgradeAlert(d); return a.State == alert.Resolved }, 10*time.Second, 10*time.Millisecond,
		"the running version back in place resolves the alert")

	relink(t, script(t, dir, "beacon-3", `[ "$*" = "daemon --listen `+addr+` --preflight" ] || exit 9`), link)
	select {
	case argv := <-execs:
		assert.Equal(t, []string{"/bin/sh", link, "daemon", "--listen", addr}, argv)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the daemon did not exec the good build")
	}
	require.ErrorContains(t, <-done, "fake exec")

	assert.True(t, popsOn(t, local, localNames, "local"), "the go-ipc stream follows the restart")
	assert.True(t, popsOn(t, remote, remoteNames, "remote"), "the TCP stream follows the restart")
	_, set := os.LookupEnv(ListenFDEnv)
	assert.False(t, set, "the next daemon takes the listener, and no check inherits it")
	select {
	case err := <-localEnded:
		assert.Fail(t, "the go-ipc stream ended at the upgrade", "%v", err)
	case err := <-remoteEnded:
		assert.Fail(t, "the TCP stream ended at the upgrade", "%v", err)
	default:
	}
}

// The socket stays open when the listener it came from closes, as the
// daemon's servers shut down before the exec.
func TestInheritedListenerOutlivesItsSource(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	fd, err := inheritable(l)
	require.NoError(t, err)
	require.NoError(t, l.Close())

	t.Setenv(ListenFDEnv, strconv.Itoa(fd))
	got := inheritedListener()
	require.NotNil(t, got)
	defer got.Close()
	_, set := os.LookupEnv(ListenFDEnv)
	assert.False(t, set, "no check inherits the descriptor")
	assert.Equal(t, addr, got.Addr().String())
	accepted := make(chan error, 1)
	go func() {
		c, err := got.Accept()
		if err == nil {
			c.Close()
		}
		accepted <- err
	}()
	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	c.Close()
	require.NoError(t, <-accepted)
}

func TestInheritedListenerRejectsABadDescriptor(t *testing.T) {
	t.Setenv(ListenFDEnv, "not a number")
	assert.Nil(t, inheritedListener())
	_, set := os.LookupEnv(ListenFDEnv)
	assert.False(t, set)

	t.Setenv(ListenFDEnv, "999999")
	assert.Nil(t, inheritedListener(), "a descriptor that is not open is no listener")
	assert.Nil(t, inheritedListener(), "no variable is no listener")
}

func TestBinaryWatchWaitsForAWriteToEnd(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Unix(1_700_000_000, 0)
	p := newBinary(t, dir, "beacon", "v1", t0)
	running, err := os.Stat(p)
	require.NoError(t, err)
	w := &binaryWatch{path: p, running: running}

	// A copy over the file in place keeps the inode.
	newBinary(t, dir, "beacon", "v2 part", t0.Add(time.Minute))
	state, _ := w.look()
	assert.Equal(t, lookChanging, state)
	newBinary(t, dir, "beacon", "v2 all of it", t0.Add(2*time.Minute))
	state, _ = w.look()
	assert.Equal(t, lookChanging, state, "a file that changed since the last look still writes")
	state, _ = w.look()
	assert.Equal(t, lookNew, state)

	// The file back in place is the running one again.
	newBinary(t, dir, "beacon", "v1", t0)
	state, _ = w.look()
	assert.Equal(t, lookRunning, state)
}

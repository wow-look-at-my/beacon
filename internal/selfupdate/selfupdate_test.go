package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func watch(t *testing.T, link, running string) *Watcher {
	t.Helper()
	info, err := os.Stat(running)
	require.NoError(t, err)
	return NewWatcher(link, info)
}

// TestLookFindsAHomebrewUpgrade lays out a Cellar link, then moves it to a
// new version as brew upgrade does.
func TestLookFindsAHomebrewUpgrade(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Unix(1_700_000_000, 0)
	old := newBinary(t, dir, "beacon-1", "v1", t0)
	link := filepath.Join(dir, "beacon")
	require.NoError(t, os.Symlink(old, link))
	w := watch(t, link, old)

	state, _ := w.Look()
	assert.Equal(t, Running, state)

	// brew unlinks the version before it links the new one.
	require.NoError(t, os.Remove(link))
	state, _ = w.Look()
	assert.Equal(t, Missing, state, "a link that is gone in the middle of an upgrade is no upgrade")

	newer := newBinary(t, dir, "beacon-2", "v2", t0.Add(time.Hour))
	require.NoError(t, os.Symlink(newer, link))
	state, _ = w.Look()
	assert.Equal(t, Changing, state, "the first look at a new file waits for a second")
	state, cur := w.Look()
	assert.Equal(t, New, state)
	want, err := os.Stat(newer)
	require.NoError(t, err)
	assert.True(t, os.SameFile(want, cur))
}

func TestLookWaitsForAWriteToEnd(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Unix(1_700_000_000, 0)
	p := newBinary(t, dir, "beacon", "v1", t0)
	w := watch(t, p, p)

	// A copy over the file in place keeps the inode.
	newBinary(t, dir, "beacon", "v2 part", t0.Add(time.Minute))
	state, _ := w.Look()
	assert.Equal(t, Changing, state)
	newBinary(t, dir, "beacon", "v2 all of it", t0.Add(2*time.Minute))
	state, _ = w.Look()
	assert.Equal(t, Changing, state, "a file that changed since the last look still writes")
	state, _ = w.Look()
	assert.Equal(t, New, state)

	// The file back in place is the running one again.
	newBinary(t, dir, "beacon", "v1", t0)
	state, _ = w.Look()
	assert.Equal(t, Running, state)
}

// TestFollowProbesEachNewBinary runs a broken build, then the running
// version again, then a good build that must get the arguments.
func TestFollowProbesEachNewBinary(t *testing.T) {
	dir := t.TempDir()
	running := script(t, dir, "beacon-1", "exit 0")
	link := filepath.Join(dir, "beacon")
	relink(t, running, link)
	w := watch(t, link, running)

	failed := make(chan error, 4)
	back := make(chan struct{}, 4)
	found := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		path, ok := w.Follow(ctx, 10*time.Millisecond, []string{"tray", "--replace"}, Hooks{
			Failed: func(err error) { failed <- err },
			Back:   func() { back <- struct{}{} },
		})
		if ok {
			found <- path
		}
	}()

	relink(t, script(t, dir, "beacon-2", "echo this build is broken >&2; exit 3"), link)
	select {
	case err := <-failed:
		assert.ErrorContains(t, err, "this build is broken")
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the broken build did not fail its probe")
	}

	relink(t, running, link)
	select {
	case <-back:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the running version back in place was not reported")
	}

	relink(t, script(t, dir, "beacon-3", `[ "$*" = "tray --replace --preflight" ] || exit 9`), link)
	select {
	case path := <-found:
		assert.Equal(t, link, path)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the good build was not found")
	}
}

func TestFollowEndsWithItsContext(t *testing.T) {
	dir := t.TempDir()
	p := script(t, dir, "beacon", "exit 0")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, ok := watch(t, p, p).Follow(ctx, time.Millisecond, nil, Hooks{})
	assert.False(t, ok)
}

func TestProbeReportsAFailureWithNoOutput(t *testing.T) {
	p := script(t, t.TempDir(), "beacon", "exit 4")
	err := Probe(context.Background(), p, nil)
	require.Error(t, err)
	assert.Equal(t, "exit status 4", err.Error())
	assert.Equal(t, "…"+"cdef", tailText("abcdef", 4))
	assert.Equal(t, []string{"/bin/sh", "/p", "tray"}, Argv("/p", []string{"tray"}))
}

func TestSelfWatchesTheTestBinary(t *testing.T) {
	w, err := Self()
	require.NoError(t, err)
	state, _ := w.Look()
	assert.Equal(t, Running, state)
}

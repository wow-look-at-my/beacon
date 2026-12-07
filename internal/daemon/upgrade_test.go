package daemon

import (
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

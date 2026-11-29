//go:build unix

package tray

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tray.lock")
	release, err := Lock(p)
	require.NoError(t, err)
	_, err = Lock(p)
	require.ErrorContains(t, err, "already running")
	release()
	release, err = Lock(p)
	require.NoError(t, err)
	release()
	_, err = Lock(filepath.Join(t.TempDir(), "missing", "x.lock"))
	require.Error(t, err)
}

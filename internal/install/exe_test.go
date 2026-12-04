package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// brew builds a Homebrew prefix with one version of beacon in its Cellar,
// and returns the prefix and the binary.
func brew(t *testing.T) (prefix, cellar string) {
	t.Helper()
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	cellar = filepath.Join(prefix, "Cellar", "beacon", "1.2.3", "bin", "beacon")
	require.NoError(t, os.MkdirAll(filepath.Dir(cellar), 0o755))
	require.NoError(t, os.WriteFile(cellar, []byte("x"), 0o755))
	return prefix, cellar
}

func link(t *testing.T, target, path string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.Symlink(target, path))
	return path
}

func TestStableExeKeepsTheBrewLink(t *testing.T) {
	prefix, cellar := brew(t)
	bin := link(t, "../Cellar/beacon/1.2.3/bin/beacon", filepath.Join(prefix, "bin", "beacon"))

	got, err := StableExe(cellar, bin)
	require.NoError(t, err)
	assert.Equal(t, bin, got, "the invoked link stays valid after an upgrade")

	got, err = StableExe(cellar, cellar)
	require.NoError(t, err)
	assert.Equal(t, bin, got, "a Cellar path maps to the link in the prefix")

	t.Setenv("PATH", filepath.Join(prefix, "bin"))
	got, err = StableExe(cellar, "beacon")
	require.NoError(t, err)
	assert.Equal(t, bin, got, "a bare name resolves through PATH")
}

func TestStableExeUsesTheOptLink(t *testing.T) {
	prefix, cellar := brew(t)
	opt := link(t, "../Cellar/beacon/1.2.3", filepath.Join(prefix, "opt", "beacon"))

	got, err := StableExe(cellar, cellar)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(opt, "bin", "beacon"), got)
}

func TestStableExeIgnoresALinkToAnotherVersion(t *testing.T) {
	prefix, cellar := brew(t)
	other := filepath.Join(prefix, "Cellar", "beacon", "1.2.4", "bin", "beacon")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0o755))
	require.NoError(t, os.WriteFile(other, []byte("y"), 0o755))
	link(t, "../Cellar/beacon/1.2.4/bin/beacon", filepath.Join(prefix, "bin", "beacon"))

	got, err := StableExe(cellar, cellar)
	require.NoError(t, err)
	assert.Equal(t, cellar, got, "no link leads to this binary")
}

func TestStableExeOutsideACellarResolves(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	real := filepath.Join(dir, "beacon")
	require.NoError(t, os.WriteFile(real, []byte("x"), 0o755))
	l := link(t, real, filepath.Join(dir, "b"))

	got, err := StableExe(l, l)
	require.NoError(t, err)
	assert.Equal(t, real, got)

	_, err = StableExe(filepath.Join(dir, "missing"), "")
	require.Error(t, err)
}

func TestServicePath(t *testing.T) {
	p, err := Make(Options{
		OS: "linux", Home: "/h", Exe: "/home/linuxbrew/.linuxbrew/bin/beacon",
		Path: "/usr/bin:/home/linuxbrew/.linuxbrew/bin:relative::/my tools/50%/bin",
	})
	require.NoError(t, err)
	assert.Contains(t, string(p.Files[0].Body),
		`Environment="PATH=/home/linuxbrew/.linuxbrew/bin:/usr/bin:/my tools/50%%/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/sbin:/bin"`+"\n",
		"the directory of the binary is first, then the PATH of the installing shell")

	p, err = Make(Options{OS: "darwin", Home: "/Users/m", Exe: "/opt/homebrew/bin/beacon", Path: "/a&b:/usr/bin"})
	require.NoError(t, err)
	assert.Contains(t, string(p.Files[0].Body), "<string>/opt/homebrew/bin:/a&amp;b:/usr/bin:/usr/local/bin:/bin:/usr/sbin:/sbin</string>")
}

func TestInstallReplacesARunningTray(t *testing.T) {
	p, err := Make(Options{OS: "linux", Home: "/h", Exe: "/b", TrayArgs: []string{"--server", "http://d:1"}})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"/bin/sh", "/b", "tray", "--server", "http://d:1", "--replace"}}, p.Spawn)
	assert.NotContains(t, string(p.Files[1].Body), "--replace", "a tray that starts at login replaces nothing")
}

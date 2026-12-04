package install

import _ "embed"

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinuxPlan(t *testing.T) {
	p, err := Make(Options{OS: "linux", Home: "/h", Exe: "/opt/my apps/beacon", DaemonArgs: []string{"--listen", ":7777"}})
	require.NoError(t, err)
	require.Len(t, p.Files, 3)
	assert.Equal(t, "/h/.config/systemd/user/beacon.service", p.Files[0].Path)
	assert.Contains(t, string(p.Files[0].Body), `ExecStart=/bin/sh "/opt/my apps/beacon" daemon --listen :7777`, "an APE starts through a shell")
	assert.Equal(t, "/h/.config/autostart/beacon-tray.desktop", p.Files[1].Path)
	assert.Contains(t, string(p.Files[1].Body), `Exec=/bin/sh "/opt/my apps/beacon" tray`)
	assert.Equal(t, "/h/.local/share/applications/beacon.desktop", p.Files[2].Path)
	assert.Equal(t, []string{"systemctl", "--user", "enable", "--now", "beacon.service"}, p.Commands[1])
	assert.Equal(t, [][]string{{"/bin/sh", "/opt/my apps/beacon", "tray", "--replace"}}, p.Spawn)
}

func TestTrayOnlyPlan(t *testing.T) {
	p, err := Make(Options{OS: "linux", Home: "/h", Exe: "/b", NoDaemon: true, TrayArgs: []string{"--server", "http://desk:7777"}})
	require.NoError(t, err)
	require.Len(t, p.Files, 2)
	assert.Empty(t, p.Commands)
	assert.Contains(t, string(p.Files[0].Body), "Exec=/bin/sh /b tray --server http://desk:7777")
}

func TestDarwinPlan(t *testing.T) {
	p, err := Make(Options{OS: "darwin", Home: "/Users/m", Exe: "/usr/local/bin/beacon", TrayArgs: []string{"--token-file", "/a&b"}})
	require.NoError(t, err)
	require.Len(t, p.Files, 2)
	assert.Equal(t, "/Users/m/Library/LaunchAgents/io.beacon.daemon.plist", p.Files[0].Path)
	tray := string(p.Files[1].Body)
	assert.Contains(t, tray, "<string>io.beacon.tray</string>")
	assert.Contains(t, tray, testDarwinPlanXml)
	assert.Contains(t, tray, "/opt/homebrew/bin", "launchd gives no Homebrew PATH")
	assert.Contains(t, tray, "<string>/a&amp;b</string>")
	assert.Contains(t, tray, "/Users/m/Library/Logs/io.beacon.tray.log")
	assert.Len(t, p.Commands, 4)
	assert.Equal(t, "bootstrap", p.Commands[1][1])
}

func TestPlanErrors(t *testing.T) {
	_, err := Make(Options{OS: "plan9"})
	require.ErrorContains(t, err, "not plan9")
	_, err = Make(Options{OS: "linux", NoDaemon: true, NoTray: true})
	require.ErrorContains(t, err, "nothing to install")
}

func TestQuote(t *testing.T) {
	assert.Equal(t, `a "b c" "" "d\"e" "f\\g"`, quote([]string{"a", "b c", "", `d"e`, `f\g`}))
}

func TestWriteAndRun(t *testing.T) {
	dir := t.TempDir()
	p := Plan{
		Files:    []File{{Path: filepath.Join(dir, "a", "b.txt"), Body: []byte("x")}},
		Commands: [][]string{{"true"}, {"launchctl", "bootout", "x"}},
		Spawn:    [][]string{{"true"}},
	}
	require.NoError(t, p.Write())
	b, err := os.ReadFile(p.Files[0].Path)
	require.NoError(t, err)
	assert.Equal(t, "x", string(b))
	devnull, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer devnull.Close()
	require.NoError(t, p.Run(devnull))
	err = Plan{Commands: [][]string{{"false"}}}.Run(devnull)
	require.ErrorContains(t, err, "false")
	err = Plan{Spawn: [][]string{{filepath.Join(dir, "missing")}}}.Run(devnull)
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), filepath.Join(dir, "missing")))
}

//go:embed testdata/test-darwin-plan.xml
var testDarwinPlanXml string

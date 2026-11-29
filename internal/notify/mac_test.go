package notify

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
)

// fakeTools puts stand-ins with the given names first, and alone, on PATH.
// It returns the file that logs their arguments.
func fakeTools(t *testing.T, names ...string) string {
	dir := t.TempDir()
	src, err := os.ReadFile("testdata/fake-tool.sh")
	require.NoError(t, err)
	for _, n := range names {
		require.NoError(t, os.WriteFile(filepath.Join(dir, n), src, 0o755))
	}
	log := filepath.Join(dir, "log")
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("FAKE_LOG", log)
	return log
}

func logged(t *testing.T, log string) []string {
	b, err := os.ReadFile(log)
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestMacTerminalNotifier(t *testing.T) {
	if _, err := os.Stat("/usr/bin/terminal-notifier"); err == nil {
		t.Skip("a real terminal-notifier is on the fixed part of PATH")
	}
	log := fakeTools(t, "terminal-notifier", "osascript")
	n, err := newMacTools()
	require.NoError(t, err)
	assert.Contains(t, n.Describe(), "terminal-notifier")
	assert.Nil(t, n.Actions())

	require.NoError(t, n.Show(alert.Alert{ID: "disk/full/sda", Title: "disk full", Body: "97%", URL: "https://x", Severity: alert.Page}))
	assert.Equal(t, []string{
		"terminal-notifier", "-title", AppName, "-subtitle", "disk full", "-message", "97%",
		"-group", "disk/full/sda", "-open", "https://x", "-sound", "default", "-ignoreDnD",
	}, logged(t, log))

	require.NoError(t, os.Remove(log))
	require.NoError(t, n.Show(alert.Alert{ID: "b", Source: "ci", Title: "t", Severity: alert.Banner}))
	assert.Equal(t, []string{"terminal-notifier", "-title", AppName, "-subtitle", "t", "-message", "ci", "-group", "b"}, logged(t, log),
		"a banner has no sound and does not pass Focus")

	require.NoError(t, os.Remove(log))
	require.NoError(t, n.Retract("b"))
	assert.Equal(t, []string{"terminal-notifier", "-remove", "b"}, logged(t, log))
	require.NoError(t, n.Close())

	// macOS can refuse terminal-notifier. The alert then goes through osascript.
	t.Setenv("FAKE_FAIL", "terminal-notifier")
	require.NoError(t, os.Remove(log))
	require.NoError(t, n.Show(alert.Alert{ID: "b", Title: "disk full", Body: "97%", Severity: alert.Banner}))
	got := logged(t, log)
	assert.Equal(t, "terminal-notifier", got[0])
	assert.Contains(t, got, "osascript")
	assert.Equal(t, []string{"disk full", "97%"}, got[len(got)-2:])
	require.ErrorContains(t, n.Retract("b"), "nope")

	t.Setenv("FAKE_FAIL", "all")
	err = n.Show(alert.Alert{ID: "b", Title: "t"})
	require.ErrorContains(t, err, "terminal-notifier")
	require.ErrorContains(t, err, "osascript")
}

func TestMacOsascriptFallback(t *testing.T) {
	log := fakeTools(t, "osascript")
	n, err := newMacTools()
	require.NoError(t, err)
	assert.Contains(t, n.Describe(), "cannot be retracted")

	require.NoError(t, n.Show(alert.Alert{ID: "p", Title: "disk full", Body: "97%", Severity: alert.Page}))
	got := logged(t, log)
	assert.Equal(t, "osascript", got[0])
	assert.Contains(t, got, `display notification (item 2 of argv) with title (item 1 of argv) sound name "Sosumi"`)
	assert.Equal(t, []string{"disk full", "97%"}, got[len(got)-2:], "the text travels as arguments, never inside the script")

	require.NoError(t, os.Remove(log))
	require.NoError(t, n.Retract("p"))
	_, err = os.Stat(log)
	assert.ErrorIs(t, err, os.ErrNotExist, "osascript cannot retract, so nothing runs")
}

func TestMacNoTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := newMacTools()
	require.ErrorContains(t, err, "neither terminal-notifier nor osascript")
}

// TestMacRealNotification posts one notification through the real backend
// that New picks on a macOS host.
func TestMacRealNotification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs macOS; the stand-in tests cover the command lines on this host")
	}
	n, err := New()
	require.NoError(t, err)
	defer n.Close()
	t.Log(n.Describe())
	require.NoError(t, n.Show(alert.Alert{ID: "beacon/test/ci", Title: "beacon CI", Body: "a test notification", Severity: alert.Banner}),
		"a host that refuses terminal-notifier still shows the alert through osascript")
}

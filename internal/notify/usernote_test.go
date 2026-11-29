package notify

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

func TestWriteIdentityBundle(t *testing.T) {
	dir := t.TempDir()
	app, err := WriteIdentityBundle(dir, "io.example.beacon", "/opt/it's here/beacon")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "beacon.app"), app)

	plist, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	require.NoError(t, err)
	assert.Contains(t, string(plist), "<string>io.example.beacon</string>")
	assert.Contains(t, string(plist), "LSUIElement")

	launcher := filepath.Join(app, "Contents", "MacOS", "beacon")
	body, err := os.ReadFile(launcher)
	require.NoError(t, err)
	assert.Contains(t, string(body), `exec /bin/sh '/opt/it'\''s here/beacon' tray`, "the path is quoted for the shell")
	info, err := os.Stat(launcher)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&0o100, "the launcher is executable")

	_, err = WriteIdentityBundle(filepath.Join(launcher, "under-a-file"), "x", "/b")
	require.Error(t, err)
}

func TestNativeUnavailableOffMac(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("this host has the notification center")
	}
	_, err := newUserNotifier(t.TempDir(), nil)
	require.ErrorIs(t, err, objc.ErrUnavailable)
}

// TestNativeNotification posts through the real notification center of a
// macOS host, under beacon's own identity.
func TestNativeNotification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs the macOS notification center")
	}
	u, err := newUserNotifier(t.TempDir(), nil)
	require.NoError(t, err, "the identity bundle registers and the notification center accepts the identity")
	defer u.Close()
	t.Log(u.Describe())
	objc.Pool(func() {
		main := objc.Send(objc.Class("NSBundle"), "mainBundle")
		assert.Equal(t, BundleID, objc.GoString(objc.Send(main, "bundleIdentifier")), "the process carries beacon's identity")
		other := objc.Send(objc.Class("NSBundle"), "bundleForClass:", objc.Class("NSString"))
		assert.NotEqual(t, BundleID, objc.GoString(objc.Send(other, "bundleIdentifier")), "every other bundle keeps its own")
	})

	a := alert.Alert{ID: "beacon/test/native", Title: "beacon CI", Body: "a native test notification", Severity: alert.Page}
	err = u.Show(a)
	objc.Pool(func() {
		t.Logf("show: %v; the center lists %d delivered notification(s)", err, objc.Send(objc.Send(u.center, "deliveredNotifications"), "count"))
	})
	require.NoError(t, err, "the system confirms the notification")
	require.NoError(t, u.Retract(a.ID))
	require.NoError(t, u.Retract(a.ID), "a second retract does nothing")
}

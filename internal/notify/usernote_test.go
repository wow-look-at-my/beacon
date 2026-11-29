package notify

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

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

// recorder is a fallback Notifier that keeps what it was asked to do.
type recorder struct {
	shown, retracted []string
}

func (r *recorder) Show(a alert.Alert) error { r.shown = append(r.shown, a.ID); return nil }
func (r *recorder) Retract(id string) error  { r.retracted = append(r.retracted, id); return nil }
func (r *recorder) Actions() <-chan Action   { return nil }
func (r *recorder) Describe() string         { return "the recorder" }
func (r *recorder) Close() error             { return nil }

var (
	nativeOnce sync.Once
	nativeUser *userNotifier
	nativeErr  error
)

// native returns the native notifier of the test binary. The process has one
// notification delegate, so it has one notifier, as beacon does.
func native(t *testing.T) *userNotifier {
	nativeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "beacon-identity")
		if err != nil {
			nativeErr = err
			return
		}
		register := registerWithLaunchServices
		if fakeHost != nil {
			register = func(string) error { return nil }
		}
		nativeUser, nativeErr = newUserNotifier(dir, nil, register)
	})
	require.NoError(t, nativeErr, "the identity bundle registers and the notification center accepts the identity")
	nativeUser.mu.Lock()
	nativeUser.fallback, nativeUser.warned = nil, false
	nativeUser.mu.Unlock()
	return nativeUser
}

// nativeChildEnv marks the child process of runNativeChild.
const nativeChildEnv = "BEACON_NATIVE_NOTIFICATION_CHILD"

// runNativeChild runs TestNativeNotification in a child process first. A
// fault inside AppKit kills the process with no message, and the test
// binary with it. The child takes that fault instead, and this test then
// fails with the crash report that macOS wrote for it.
func runNativeChild(t *testing.T, mode string) {
	started := time.Now()
	cmd := exec.Command("/bin/sh", os.Args[0], "-test.run=^TestNativeNotification$", "-test.v")
	cmd.Env = append(os.Environ(), nativeChildEnv+"="+mode)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid
	err := cmd.Wait()
	out := buf.Bytes()
	if len(out) > 6000 {
		out = out[:6000]
	}
	t.Logf("child process (%s):\n%s", mode, out)
	if err == nil {
		return
	}
	t.Errorf("the native notification child (%s) died: %v\n%s\n%s\n%s", mode, err, command("sw_vers"), systemLog(pid), crashReport(started))
}

// The modes of the child.
const (
	childIdentity = "identity"
	childShow     = "show"
)

func command(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if len(out) > 9000 {
		out = out[len(out)-9000:]
	}
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", name, err, out)
	}
	return string(out)
}

// systemLog returns what the process wrote to the macOS log. A fault inside
// a system framework states its reason there and nowhere else.
func systemLog(pid int) string {
	return "system log of the child:\n" + command("/usr/bin/log", "show", "--last", "2m", "--style", "compact",
		"--predicate", fmt.Sprintf("processID == %d", pid))
}

// crashReport returns the start of the crash report that macOS wrote after
// the given time. The system writes it a few seconds after the fault.
func crashReport(after time.Time) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "no crash report: " + err.Error()
	}
	dir := filepath.Join(home, "Library", "Logs", "DiagnosticReports")
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || info.ModTime().Before(after) {
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if len(body) > 14000 {
				body = body[:14000]
			}
			return "crash report " + e.Name() + ":\n" + string(body)
		}
	}
	entries, _ := os.ReadDir(dir)
	return fmt.Sprintf("macOS wrote no crash report under %s, which holds %d entries", dir, len(entries))
}

func TestNativeRegisterFailure(t *testing.T) {
	if fakeHost == nil {
		t.Skip("a Mac registers the bundle for real in TestNativeNotification")
	}
	_, err := newUserNotifier(t.TempDir(), nil, func(app string) error { return errors.New("no LaunchServices: " + app) })
	require.ErrorContains(t, err, "no LaunchServices")
	_, err = newUserNotifier("/dev/null/not-a-dir", nil, func(string) error { return nil })
	require.ErrorContains(t, err, "write the identity bundle")
}

// TestNativeNotification posts through the notification center under beacon's
// own identity: the real center on a macOS host, the in-memory one elsewhere.
func TestNativeNotification(t *testing.T) {
	mode := os.Getenv(nativeChildEnv)
	if fakeHost == nil && mode == "" {
		runNativeChild(t, childIdentity)
		runNativeChild(t, childShow)
		if t.Failed() {
			t.FailNow()
		}
	}
	if mode != "" {
		// The child dies of an abort with no handler, so macOS writes a crash report for it.
		_, err := objc.CCall("signal", 6, 0)
		require.NoError(t, err)
	}
	u := native(t)
	t.Log(u.Describe())
	if mode == childIdentity {
		time.Sleep(3 * time.Second)
		return
	}
	assert.Contains(t, u.Describe(), BundleID)
	objc.Pool(func() {
		main := objc.Send(objc.Class("NSBundle"), "mainBundle")
		assert.Equal(t, BundleID, objc.GoString(objc.Send(main, "bundleIdentifier")), "the process carries beacon's identity")
		other := objc.Send(objc.Class("NSBundle"), "bundleForClass:", objc.Class("NSString"))
		assert.NotEqual(t, BundleID, objc.GoString(objc.Send(other, "bundleIdentifier")), "every other bundle keeps its own")
	})

	a := alert.Alert{ID: "beacon/test/native", Title: "beacon CI", Body: "a native test notification", Severity: alert.Page}
	err := u.Show(a)
	objc.Pool(func() {
		t.Logf("show: %v; the center lists %d delivered notification(s)", err, objc.Send(objc.Send(u.center, "deliveredNotifications"), "count"))
	})
	require.NoError(t, err, "the system confirms the notification")
	if fakeHost != nil {
		assert.Equal(t, []string{a.ID}, fakeHost.Delivered())
		require.NoError(t, u.Show(a), "a second pop replaces the first")
		assert.Equal(t, []string{a.ID}, fakeHost.Delivered())
	}
	require.NoError(t, u.Retract(a.ID))
	require.NoError(t, u.Retract(a.ID), "a second retract does nothing")
	if fakeHost != nil {
		assert.Empty(t, fakeHost.Delivered())
	}
	require.NoError(t, u.Close())
}

func TestNativeClicksBecomeActions(t *testing.T) {
	if fakeHost == nil {
		t.Skip("nothing can click a notification on the CI Mac; the in-memory host covers the mapping")
	}
	u := native(t)
	a := alert.Alert{ID: "disk/full/sda", Title: "disk full", Severity: alert.Banner}
	require.NoError(t, u.Show(a))
	for kind, want := range map[uintptr]string{objc.NoteActionClicked: ActionAck, objc.NoteContentsClicked: ActionDefault} {
		fakeHost.ClickNotification(a.ID, kind)
		select {
		case got := <-u.Actions():
			assert.Equal(t, Action{AlertID: a.ID, Name: want}, got)
		case <-time.After(10 * time.Second):
			t.Fatal("the click did not become an action")
		}
	}
	fakeHost.ClickNotification("nobody/knows/this", objc.NoteActionClicked)
	require.NoError(t, u.Retract(a.ID))
}

// TestNativeUnconfirmedGoesToFallback covers a Mac that does not let beacon
// notify: the system reports no delivery.
func TestNativeUnconfirmedGoesToFallback(t *testing.T) {
	if fakeHost == nil {
		t.Skip("a real Mac cannot be made to refuse on demand; the in-memory host covers it")
	}
	u := native(t)
	fakeHost.SetConfirm(false)
	defer fakeHost.SetConfirm(true)
	a := alert.Alert{ID: "ci/failed/1", Title: "CI failed", Severity: alert.Banner}

	err := u.Show(a)
	require.ErrorContains(t, err, "did not confirm", "with no fallback the caller hears about it")

	rec := &recorder{}
	u.mu.Lock()
	u.fallback = rec
	u.mu.Unlock()
	assert.Contains(t, u.Describe(), "the recorder")
	start := time.Now()
	require.NoError(t, u.Show(a))
	assert.GreaterOrEqual(t, time.Since(start), DeliveryTimeout, "the first alert waits for the confirmation")
	start = time.Now()
	require.NoError(t, u.Show(a))
	assert.Less(t, time.Since(start), DeliveryTimeout, "later alerts go straight to the fallback")
	assert.Equal(t, []string{a.ID, a.ID}, rec.shown)
	require.NoError(t, u.Retract(a.ID))
	assert.Equal(t, []string{a.ID}, rec.retracted, "the fallback retracts what it showed")
	require.NoError(t, u.Close())
}

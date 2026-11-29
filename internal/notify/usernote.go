// usernote.go posts macOS notifications in-process through the notification
// center, with no helper program.

package notify

import (
	"bytes"
	"embed"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/wow-look-at-my/tray-tool/internal/alert"
	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

//go:embed templates/*
var templates embed.FS

// BundleID is the identity that beacon's notifications carry on macOS.
const BundleID = "io.pazer.beacon"

// lsregister records an application bundle with LaunchServices, which is how macOS learns that an identifier names a real application.
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister"

// DeliveryTimeout is how long Show waits for the system to confirm a notification before the alert goes through the fallback.
var DeliveryTimeout = 3 * time.Second

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func renderTemplate(name string, data any) ([]byte, error) {
	t, err := template.New(name).Funcs(template.FuncMap{"sh": shQuote, "xml": xmlText}).ParseFS(templates, "templates/"+name)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// WriteIdentityBundle writes a minimal application bundle for id under dir
// and returns its path. beacon itself is a bare executable. The bundle is
// what gives its notifications a name, an entry in System Settings, and a
// permission of their own.
func WriteIdentityBundle(dir, id, exe string) (string, error) {
	app := filepath.Join(dir, "beacon.app")
	plist, err := renderTemplate("Info.plist", map[string]string{"ID": id})
	if err != nil {
		return "", err
	}
	launcher, err := renderTemplate("launcher.sh", map[string]string{"Exe": exe})
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), plist, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "beacon"), launcher, 0o755); err != nil {
		return "", err
	}
	return app, nil
}

// registerWithLaunchServices records the identity bundle with macOS.
func registerWithLaunchServices(app string) error {
	if out, err := exec.Command(lsregister, "-f", app).CombinedOutput(); err != nil {
		return fmt.Errorf("register %s with LaunchServices: %w: %s", app, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// userNotifier is the native macOS backend.
type userNotifier struct {
	center   objc.ID
	fallback Notifier
	actions  chan Action

	mu        sync.Mutex
	notes     map[string]objc.ID
	byHash    map[uintptr]string
	delivered map[uintptr]chan struct{}
	warned    bool
}

// newUserNotifier registers the identity bundle, takes its identifier for
// this process, and connects to the notification center. fallback shows an
// alert that the system does not confirm.
func newUserNotifier(bundleDir string, fallback Notifier, register func(app string) error) (*userNotifier, error) {
	if err := objc.Load(); err != nil {
		return nil, err
	}
	cls := objc.Class("NSUserNotificationCenter")
	if cls == 0 || objc.Class("NSUserNotification") == 0 {
		return nil, errors.New("this macOS has no NSUserNotificationCenter")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	app, err := WriteIdentityBundle(bundleDir, BundleID, exe)
	if err != nil {
		return nil, fmt.Errorf("write the identity bundle: %w", err)
	}
	if err := register(app); err != nil {
		return nil, err
	}
	if err := objc.SetBundleIdentifier(BundleID); err != nil {
		return nil, err
	}
	u := &userNotifier{
		fallback:  fallback,
		actions:   make(chan Action, 32),
		notes:     map[string]objc.ID{},
		byHash:    map[uintptr]string{},
		delivered: map[uintptr]chan struct{}{},
	}
	var failed error
	objc.Pool(func() {
		u.center = objc.Send(cls, "defaultUserNotificationCenter")
		if u.center == 0 {
			failed = errors.New("the notification center refused the identity " + BundleID)
			return
		}
		delegate, events, err := objc.NotificationDelegate()
		if err != nil {
			failed = err
			return
		}
		objc.Send(u.center, "setDelegate:", delegate)
		go u.listen(events)
	})
	if failed != nil {
		return nil, failed
	}
	return u, nil
}

func (u *userNotifier) Describe() string {
	d := "the macOS notification center, as " + BundleID
	if u.fallback != nil {
		d += "; an alert that the system does not confirm goes through " + u.fallback.Describe()
	}
	return d
}

func (u *userNotifier) Actions() <-chan Action { return u.actions }

func (u *userNotifier) listen(events <-chan objc.NoteEvent) {
	for ev := range events {
		u.mu.Lock()
		id, known := u.byHash[ev.Hash]
		waiter := u.delivered[ev.Hash]
		if ev.Kind == objc.NoteDelivered {
			delete(u.delivered, ev.Hash)
		}
		u.mu.Unlock()
		switch ev.Kind {
		case objc.NoteDelivered:
			if waiter != nil {
				close(waiter)
			}
		case objc.NoteActionClicked:
			if known {
				u.actions <- Action{AlertID: id, Name: ActionAck}
			}
		case objc.NoteContentsClicked:
			if known {
				u.actions <- Action{AlertID: id, Name: ActionDefault}
			}
		}
	}
}

func setString(obj objc.ID, sel, value string) {
	s := objc.String(value)
	objc.Send(obj, sel, s)
	objc.Release(s)
}

func (u *userNotifier) Show(a alert.Alert) error {
	u.mu.Lock()
	broken := u.warned && u.fallback != nil
	u.mu.Unlock()
	if broken {
		// The system did not confirm an earlier notification. Each further try would hold the caller for the whole timeout.
		return u.fallback.Show(a)
	}
	confirmed := make(chan struct{})
	objc.Pool(func() {
		n := objc.Send(objc.Send(objc.Class("NSUserNotification"), "alloc"), "init")
		setString(n, "setTitle:", a.Title)
		if a.Body != "" {
			setString(n, "setInformativeText:", a.Body)
		}
		ident := objc.String(a.ID)
		objc.Send(n, "setIdentifier:", ident)
		hash := objc.Send(ident, "hash")
		objc.Release(ident)
		objc.Send(n, "setHasActionButton:", 1)
		setString(n, "setActionButtonTitle:", "Ack")
		if a.Severity == alert.Page {
			setString(n, "setSoundName:", "DefaultSoundName")
		}
		u.mu.Lock()
		old := u.notes[a.ID]
		u.notes[a.ID] = n
		u.byHash[hash] = a.ID
		u.delivered[hash] = confirmed
		u.mu.Unlock()
		if old != 0 {
			objc.Send(u.center, "performSelectorOnMainThread:withObject:waitUntilDone:", objc.Sel("removeDeliveredNotification:"), old, 0)
			objc.Release(old)
		}
		// The delivery does not wait for the main thread.
		objc.Send(u.center, "performSelectorOnMainThread:withObject:waitUntilDone:", objc.Sel("deliverNotification:"), n, 0)
	})
	select {
	case <-confirmed:
		return nil
	case <-time.After(DeliveryTimeout):
	}
	if n := u.forget(a.ID); n != 0 {
		objc.Pool(func() { objc.Release(n) })
	}
	err := fmt.Errorf("the macOS notification center did not confirm the notification within %s", DeliveryTimeout)
	if u.fallback == nil {
		return err
	}
	u.mu.Lock()
	first := !u.warned
	u.warned = true
	u.mu.Unlock()
	if first {
		slog.Error("native notifications are not confirmed; alerts go through the fallback. Check System Settings > Notifications > beacon", "err", err, "fallback", u.fallback.Describe())
	}
	return u.fallback.Show(a)
}

// forget drops the record of an alert's notification and returns it.
func (u *userNotifier) forget(alertID string) objc.ID {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := u.notes[alertID]
	delete(u.notes, alertID)
	for h, id := range u.byHash {
		if id == alertID {
			delete(u.byHash, h)
			delete(u.delivered, h)
		}
	}
	return n
}

func (u *userNotifier) Retract(alertID string) error {
	n := u.forget(alertID)
	if n == 0 {
		if u.fallback != nil {
			return u.fallback.Retract(alertID)
		}
		return nil
	}
	objc.Pool(func() {
		objc.Send(u.center, "performSelectorOnMainThread:withObject:waitUntilDone:", objc.Sel("removeDeliveredNotification:"), n, 0)
		objc.Release(n)
	})
	return nil
}

func (u *userNotifier) Close() error {
	if u.fallback != nil {
		return u.fallback.Close()
	}
	return nil
}

// mac.go holds macNotifier.

package notify

import (
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"

	"github.com/wow-look-at-my/tray-tool/internal/alert"
)

// macNotifier runs terminal-notifier when it is on PATH.
type macNotifier struct {
	tn string
}

// newMac picks terminal-notifier or osascript.
func newMac() (Notifier, error) {
	if p, err := exec.LookPath("terminal-notifier"); err == nil {
		return &macNotifier{tn: p}, nil
	}
	if _, err := exec.LookPath("osascript"); err != nil {
		return nil, fmt.Errorf("neither terminal-notifier nor osascript is on PATH")
	}
	return &macNotifier{}, nil
}

func (m *macNotifier) Describe() string {
	if m.tn != "" {
		return "terminal-notifier (" + m.tn + "); ack from the tray menu"
	}
	return "osascript: notifications cannot be retracted, clicked through, or shown during Focus. Install terminal-notifier (brew install terminal-notifier) for those"
}

func (m *macNotifier) Actions() <-chan Action { return nil }

func (m *macNotifier) Show(a alert.Alert) error {
	body := a.Body
	if body == "" {
		body = a.Source
	}
	script := []string{"-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)"}
	if a.Severity == alert.Page {
		script[3] += ` sound name "Sosumi"`
	}
	osascript := exec.Command("osascript", append(script, "-e", "end run", a.Title, body)...)
	if m.tn == "" {
		return run(osascript)
	}
	args := []string{"-title", AppName, "-subtitle", a.Title, "-message", body, "-group", a.ID}
	if a.URL != "" {
		args = append(args, "-open", a.URL)
	}
	if a.Severity == alert.Page {
		args = append(args, "-sound", "default", "-ignoreDnD")
	}
	err := run(exec.Command(m.tn, args...))
	if err == nil {
		return nil
	}
	// macOS can refuse terminal-notifier permission to post.
	slog.Error("terminal-notifier failed; this notification goes through osascript, which cannot be retracted or opened", "alert", a.ID, "err", err)
	if oerr := run(osascript); oerr != nil {
		return errors.Join(err, oerr)
	}
	return nil
}

func run(cmd *exec.Cmd) error {
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", cmd.Path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *macNotifier) Retract(alertID string) error {
	if m.tn == "" {
		return nil
	}
	if out, err := exec.Command(m.tn, "-remove", alertID).CombinedOutput(); err != nil {
		return fmt.Errorf("terminal-notifier -remove: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *macNotifier) Close() error { return nil }

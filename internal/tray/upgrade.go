// upgrade.go holds the in-place upgrade of the tray.

package tray

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/selfupdate"
)

// HandoffEnv names the state that a tray hands to the tray that takes its place in an upgrade.
const HandoffEnv = "BEACON_TRAY_HANDOFF"

// upgradeID is the notification that says a new binary does not start.
const upgradeID = "beacon/tray/upgrade"

// Handoff is the state of a tray that the next tray takes over.
type Handoff struct {
	// Shown are the alerts that had a notification on screen.
	Shown []string `json:"shown"`
	// LastPop is the latest pop that the tray read.
	LastPop time.Time `json:"last_pop"`
}

// handOver retracts every notification of this tray and returns what the
// next tray needs to show them again. A notification that stays after this
// process ends cannot be retracted by the next one, so none stays.
func (t *Tray) handOver() Handoff {
	t.mu.Lock()
	h := Handoff{LastPop: t.lastPop}
	for id := range t.shown {
		h.Shown = append(h.Shown, id)
	}
	t.mu.Unlock()
	slices.Sort(h.Shown)
	for _, id := range h.Shown {
		t.retract(id)
	}
	return h
}

// Resume takes over the state of the tray that this replaces. The first
// snapshot shows its notifications again, and a pop that came in the gap.
func (t *Tray) Resume(h Handoff) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastPop = h.LastPop
	t.synced = true
	t.reshow = map[string]bool{}
	for _, id := range h.Shown {
		t.reshow[id] = true
	}
}

// TakeHandoff reads the state that the tray handed over, and removes it from
// the environment, so no child inherits it.
func TakeHandoff() (Handoff, bool) {
	s, ok := os.LookupEnv(HandoffEnv)
	if !ok {
		return Handoff{}, false
	}
	os.Unsetenv(HandoffEnv)
	var h Handoff
	if err := json.Unmarshal([]byte(s), &h); err != nil {
		slog.Error("bad state from the old tray; its notifications do not come back", "env", HandoffEnv, "err", err)
		return Handoff{}, false
	}
	return h, true
}

// FollowBinary restarts the tray in place on a new binary at w, with args,
// as after brew upgrade. A new binary that does not start shows a
// notification, and the tray keeps running. FollowBinary returns when ctx
// ends, or with the error of an exec that failed.
func (t *Tray) FollowBinary(ctx context.Context, w *selfupdate.Watcher, poll time.Duration, args []string, execve func(argv0 string, argv, env []string) error) error {
	path, ok := w.Follow(ctx, poll, args, selfupdate.Hooks{
		Failed: func(err error) {
			t.show(alert.Alert{ID: upgradeID, Title: "beacon: the new binary does not start", Body: fmt.Sprintf("%s: %v. The tray keeps the version that runs.", w.Path, err), Severity: alert.Banner})
		},
		Back: func() { t.retract(upgradeID) },
	})
	if !ok {
		return nil
	}
	slog.Info("a new binary is in place; the tray restarts on it in place", "binary", path)
	t.retract(upgradeID)
	h := t.handOver()
	b, err := json.Marshal(h)
	if err != nil {
		t.showAgain(h.Shown)
		return err
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, HandoffEnv+"=") })
	env = append(env, HandoffEnv+"="+string(b))
	// The exec closes the connections of the notifier and the icon.
	argv := selfupdate.Argv(path, args)
	err = execve(argv[0], argv, env)
	t.showAgain(h.Shown)
	return fmt.Errorf("exec %s: %w", path, err)
}

// showAgain shows the notifications of ids again, after an exec that failed.
func (t *Tray) showAgain(ids []string) {
	t.mu.Lock()
	var again []alert.Alert
	for _, id := range ids {
		if a, ok := t.alerts[id]; ok {
			again = append(again, a)
		}
	}
	t.mu.Unlock()
	for _, a := range again {
		t.show(a)
	}
}

package tray

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/notify"
	"github.com/wow-look-at-my/beacon/internal/selfupdate"
	"github.com/wow-look-at-my/beacon/internal/server"
)

func (n *fakeNotifier) shownIDs() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.shown)
}

func (n *fakeNotifier) retractedIDs() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.retracted)
}

// A tray that resumes shows the notifications of the tray again, at its first
// snapshot only.
func TestResumeShowsTheOldTraysNotifications(t *testing.T) {
	n := &fakeNotifier{actions: make(chan notify.Action, 4)}
	tr := New(nil, n, &fakeUI{}, func() {})
	t0 := time.Now().Add(-time.Minute)
	banner := alert.Alert{ID: "emit/event/banner", State: alert.Firing, Severity: alert.Banner, NotifiedAt: t0}
	gone := alert.Alert{ID: "emit/event/gone", State: alert.Resolved, Severity: alert.Banner, NotifiedAt: t0}
	tr.Resume(Handoff{Shown: []string{banner.ID, gone.ID}, LastPop: t0})
	tr.snapshot(server.State{Alerts: []alert.Alert{banner, gone}})
	assert.Equal(t, []string{banner.ID}, n.shownIDs(), "a firing alert comes back, a resolved one does not")

	tr.shown = map[string]bool{}
	tr.snapshot(server.State{Alerts: []alert.Alert{banner}})
	assert.Len(t, n.shownIDs(), 1, "only the first snapshot shows them again")
}

func TestTakeHandoff(t *testing.T) {
	_, ok := TakeHandoff()
	assert.False(t, ok, "no variable is no handoff")

	want := Handoff{Shown: []string{"a"}, LastPop: time.Unix(1_700_000_000, 0).UTC()}
	b, err := json.Marshal(want)
	require.NoError(t, err)
	t.Setenv(HandoffEnv, string(b))
	got, ok := TakeHandoff()
	require.True(t, ok)
	assert.Equal(t, want.Shown, got.Shown)
	assert.True(t, want.LastPop.Equal(got.LastPop))
	_, set := os.LookupEnv(HandoffEnv)
	assert.False(t, set, "no child inherits the handoff")

	t.Setenv(HandoffEnv, "not json")
	_, ok = TakeHandoff()
	assert.False(t, ok)
}

// script writes a shell script in dir that runs body.
func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	return p
}

// relink points link at target, as brew link does.
func relink(t *testing.T, target, link string) {
	t.Helper()
	tmp := link + ".tmp"
	require.NoError(t, os.Symlink(target, tmp))
	require.NoError(t, os.Rename(tmp, link))
}

// TestFollowBinaryRestartsTheTray runs a broken build, then the running one
// again, then a good build. The fake exec fails, so the tray shows its
// notifications again and keeps running.
func TestFollowBinaryRestartsTheTray(t *testing.T) {
	r := newRig(t)
	_, err := r.c.Emit(context.Background(), alert.EmitSpec{Key: "p", Title: "page", Severity: alert.Page})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)

	dir := t.TempDir()
	running := script(t, dir, "beacon-1", "exit 0")
	link := filepath.Join(dir, "beacon")
	relink(t, running, link)
	info, err := os.Stat(running)
	require.NoError(t, err)
	w := selfupdate.NewWatcher(link, info)

	type call struct{ argv, env []string }
	calls := make(chan call, 1)
	execve := func(argv0 string, argv, env []string) error {
		assert.Equal(t, "/bin/sh", argv0)
		calls <- call{argv, env}
		return errors.New("fake exec")
	}
	ended := make(chan error, 1)
	go func() {
		ended <- r.tray.FollowBinary(context.Background(), w, 10*time.Millisecond, []string{"tray", "--replace"}, execve)
	}()

	relink(t, script(t, dir, "beacon-2", "echo this build is broken >&2; exit 3"), link)
	require.Eventually(t, func() bool { return slices.Contains(r.n.shownIDs(), upgradeID) }, 10*time.Second, 10*time.Millisecond,
		"a build that does not start shows a notification")
	relink(t, running, link)
	require.Eventually(t, func() bool { return slices.Contains(r.n.retractedIDs(), upgradeID) }, 10*time.Second, 10*time.Millisecond,
		"the running version back in place retracts it")

	relink(t, script(t, dir, "beacon-3", `[ "$*" = "tray --replace --preflight" ] || exit 9`), link)
	var c call
	select {
	case c = <-calls:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the tray did not exec the good build")
	}
	assert.Equal(t, []string{"/bin/sh", link, "tray", "--replace"}, c.argv)
	assert.Contains(t, r.n.retractedIDs(), "emit/event/p", "the tray retracts what it shows before the exec")
	var h Handoff
	for _, kv := range c.env {
		if v, ok := strings.CutPrefix(kv, HandoffEnv+"="); ok {
			require.NoError(t, json.Unmarshal([]byte(v), &h))
		}
	}
	assert.Equal(t, []string{"emit/event/p"}, h.Shown, "the next tray learns what to show again")
	assert.False(t, h.LastPop.IsZero())

	require.ErrorContains(t, <-ended, "fake exec")
	shown := r.n.shownIDs()
	assert.Equal(t, "emit/event/p", shown[len(shown)-1], "a failed exec shows the notifications again")
}

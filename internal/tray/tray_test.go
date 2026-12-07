package tray

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
	"github.com/wow-look-at-my/beacon/internal/daemon"
	"github.com/wow-look-at-my/beacon/internal/notify"
	"github.com/wow-look-at-my/beacon/internal/server"
)

type fakeUI struct {
	mu      sync.Mutex
	icons   int
	tooltip string
	menu    []MenuItem
}

func (u *fakeUI) SetIcon([]byte)       { u.mu.Lock(); u.icons++; u.mu.Unlock() }
func (u *fakeUI) SetTooltip(s string)  { u.mu.Lock(); u.tooltip = s; u.mu.Unlock() }
func (u *fakeUI) SetMenu(m []MenuItem) { u.mu.Lock(); u.menu = m; u.mu.Unlock() }

func (u *fakeUI) tip() string { u.mu.Lock(); defer u.mu.Unlock(); return u.tooltip }

func (u *fakeUI) find(title string) *MenuItem {
	u.mu.Lock()
	defer u.mu.Unlock()
	var walk func([]MenuItem) *MenuItem
	walk = func(items []MenuItem) *MenuItem {
		for i := range items {
			if strings.Contains(items[i].Title, title) {
				return &items[i]
			}
			if f := walk(items[i].Children); f != nil {
				return f
			}
		}
		return nil
	}
	return walk(u.menu)
}

type fakeNotifier struct {
	mu        sync.Mutex
	shown     []string
	retracted []string
	updated   []alert.Alert
	actions   chan notify.Action
}

func (n *fakeNotifier) Update(a alert.Alert) error {
	n.mu.Lock()
	n.updated = append(n.updated, a)
	n.mu.Unlock()
	return nil
}

func (n *fakeNotifier) updates() []alert.Alert {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]alert.Alert(nil), n.updated...)
}

func (n *fakeNotifier) Show(a alert.Alert) error {
	n.mu.Lock()
	n.shown = append(n.shown, a.ID)
	n.mu.Unlock()
	return nil
}

func (n *fakeNotifier) Retract(id string) error {
	n.mu.Lock()
	n.retracted = append(n.retracted, id)
	n.mu.Unlock()
	return nil
}
func (n *fakeNotifier) Actions() <-chan notify.Action { return n.actions }
func (n *fakeNotifier) Describe() string              { return "fake" }
func (n *fakeNotifier) Close() error                  { return nil }

func (n *fakeNotifier) counts() (int, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.shown), len(n.retracted)
}

type rig struct {
	dir    string
	sock   string
	c      *client.Client
	ui     *fakeUI
	n      *fakeNotifier
	tray   *Tray
	opened chan string
	stopD  func()
}

func startDaemon(t *testing.T, dir, sock string) func() {
	d, err := daemon.New(daemon.Options{ConfigPath: filepath.Join(dir, "none.xml"), StatePath: filepath.Join(dir, "s.db"), IPCName: sock, Tick: 20 * time.Millisecond})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	return func() { cancel(); <-done }
}

func newRig(t *testing.T) *rig {
	dir, err := os.MkdirTemp("", "bcn")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	r := &rig{dir: dir, sock: "bcn-" + filepath.Base(dir), ui: &fakeUI{}, n: &fakeNotifier{actions: make(chan notify.Action, 4)}, opened: make(chan string, 4)}
	r.stopD = startDaemon(t, dir, r.sock)
	t.Cleanup(func() { r.stopD() })
	r.c, err = client.New("ipc:"+r.sock, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool { _, err := r.c.State(context.Background()); return err == nil }, 5*time.Second, 10*time.Millisecond)
	r.tray = New(r.c, r.n, r.ui, func() {})
	r.tray.open = func(u string) error { r.opened <- u; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.tray.Run(ctx)
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "All clear") }, 5*time.Second, 10*time.Millisecond)
	return r
}

func TestTrayPopAckRetract(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "disk", Title: "disk full", Severity: alert.Page, URL: "https://example.test/disk"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "1 firing") }, 5*time.Second, 10*time.Millisecond)

	open := r.ui.find("Open link")
	require.NotNil(t, open)
	open.OnClick()
	assert.Equal(t, "https://example.test/disk", <-r.opened)

	ack := r.ui.find("Ack")
	require.NotNil(t, ack)
	ack.OnClick()
	require.Eventually(t, func() bool { _, n := r.n.counts(); return n == 1 }, 5*time.Second, 10*time.Millisecond, "an ack retracts the notification")
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "1 acked") }, 5*time.Second, 10*time.Millisecond)
}

func TestTrayNotificationButtons(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	a, err := r.c.Emit(ctx, alert.EmitSpec{Key: "k", Title: "x", Severity: alert.Banner, URL: "https://example.test/k"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)
	r.n.actions <- notify.Action{AlertID: a.ID, Name: notify.ActionDefault}
	assert.Equal(t, "https://example.test/k", <-r.opened)
	r.n.actions <- notify.Action{AlertID: a.ID, Name: notify.ActionAck}
	require.Eventually(t, func() bool {
		st, _ := r.c.State(ctx)
		return len(st.Alerts) == 1 && st.Alerts[0].State == alert.Acked
	}, 5*time.Second, 10*time.Millisecond)
}

func TestTrayMenuActions(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "k", Title: "thing", Severity: alert.Badge})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return r.ui.find("Silence 1 hour") != nil }, 5*time.Second, 10*time.Millisecond)
	s, _ := r.n.counts()
	assert.Equal(t, 0, s, "a badge never pops")

	r.ui.find("Silence 1 hour").OnClick()
	require.Eventually(t, func() bool { return r.ui.find("Unsilence") != nil }, 5*time.Second, 10*time.Millisecond)
	r.ui.find("Unsilence").OnClick()
	require.Eventually(t, func() bool { return r.ui.find("Silence 1 day") != nil }, 5*time.Second, 10*time.Millisecond)

	r.ui.find("Pause notifications").OnClick()
	require.Eventually(t, func() bool { return r.ui.find("paused until") != nil }, 5*time.Second, 10*time.Millisecond)
	r.ui.find("Resume notifications").OnClick()
	require.Eventually(t, func() bool { return r.ui.find("Pause notifications") != nil }, 5*time.Second, 10*time.Millisecond)

	r.ui.find("Reload config").OnClick()
	r.ui.find("Resolve").OnClick()
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "All clear") }, 5*time.Second, 10*time.Millisecond)
}

func TestTrayActionFailureIsShown(t *testing.T) {
	r := newRig(t)
	r.tray.act(context.Background(), notify.Action{AlertID: "nope", Name: notify.ActionAck})
	r.n.mu.Lock()
	defer r.n.mu.Unlock()
	require.NotEmpty(t, r.n.shown)
	assert.Equal(t, "beacon/tray/error", r.n.shown[len(r.n.shown)-1])
}

func TestTrayReconnectRepopsPages(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.c.Emit(ctx, alert.EmitSpec{Key: "p", Title: "page", Severity: alert.Page})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)

	r.stopD()
	require.Eventually(t, func() bool { return strings.Contains(r.ui.tip(), "cannot reach") }, 5*time.Second, 10*time.Millisecond)
	assert.NotNil(t, r.ui.find("Cannot reach the daemon"))

	r.tray.mu.Lock()
	r.tray.shown = map[string]bool{}
	r.tray.mu.Unlock()
	r.stopD = startDaemon(t, r.dir, r.sock)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 2 }, 10*time.Second, 20*time.Millisecond, "an unseen page pops again after a reconnect")
}

// A banner that the daemon pops while the tray is away, as while the daemon
// restarts in place, pops at the next snapshot. One that popped before the
// tray's first snapshot does not.
func TestSnapshotPopsWhatTheTrayMissed(t *testing.T) {
	n := &fakeNotifier{actions: make(chan notify.Action, 4)}
	tr := New(nil, n, &fakeUI{}, func() {})
	t0 := time.Now().Add(-time.Minute)
	old := alert.Alert{ID: "emit/event/old", State: alert.Firing, Severity: alert.Banner, NotifiedAt: t0}
	tr.snapshot(server.State{Alerts: []alert.Alert{old}})
	s, _ := n.counts()
	assert.Equal(t, 0, s, "a banner from before this tray started does not pop")

	missed := alert.Alert{ID: "emit/event/missed", State: alert.Firing, Severity: alert.Banner, NotifiedAt: t0.Add(time.Second)}
	quiet := alert.Alert{ID: "emit/event/quiet", State: alert.Firing, Severity: alert.Badge}
	tr.snapshot(server.State{Alerts: []alert.Alert{old, missed, quiet}})
	s, _ = n.counts()
	assert.Equal(t, 1, s, "the banner popped while the tray was away pops now")

	tr.shown = map[string]bool{}
	tr.snapshot(server.State{Alerts: []alert.Alert{old, missed, quiet}})
	s, _ = n.counts()
	assert.Equal(t, 1, s, "a pop the tray already read does not come again")
}

func TestTrayMenuOverflow(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for i := range MaxMenuAlerts + 3 {
		_, err := r.c.Emit(ctx, alert.EmitSpec{Key: string(rune('a' + i)), Title: "t", Severity: alert.Badge})
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return r.ui.find("and 3 more") != nil }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, r.ui.tip(), "18 firing")
}

func TestIcons(t *testing.T) {
	for _, s := range []IconSpec{{Fill: colorPage, Label: "3"}, {Fill: colorQuiet, Ring: true, Label: "!"}, {Fill: colorBadge, Label: "9+"}, {Fill: colorClear, Ring: true}} {
		img, err := png.Decode(bytes.NewReader(RenderIcon(s)))
		require.NoError(t, err)
		assert.Equal(t, iconSize, img.Bounds().Dx())
	}
	assert.Empty(t, countLabel(0))
	assert.Equal(t, "7", countLabel(7))
	assert.Equal(t, "9+", countLabel(12))

	v := view{connected: true, firing: 1, top: alert.Banner}
	assert.Equal(t, colorBanner, v.icon().Fill)
	v.top = alert.Badge
	assert.Equal(t, colorBadge, v.icon().Fill)
	v = view{connected: true, acked: 2}
	assert.Equal(t, colorQuiet, v.icon().Fill)
	assert.Equal(t, "2 acked or silenced", v.summary())
	v.firing = 1
	assert.Equal(t, "1 firing · 2 acked or silenced", v.summary())
	assert.Equal(t, "ab…", trim("ab  cdef", 3))
}

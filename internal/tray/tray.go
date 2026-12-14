// Package tray is the desktop side: it follows a daemon's event stream,
// keeps the tray icon and menu current, and shows notifications.
package tray

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
	"github.com/wow-look-at-my/beacon/internal/notify"
	"github.com/wow-look-at-my/beacon/internal/server"
)

// MenuItem is one entry of the tray menu.
type MenuItem struct {
	Title     string
	Disabled  bool
	Separator bool
	OnClick   func()
	Children  []MenuItem
}

// UI is the tray icon and its menu.
type UI interface {
	SetIcon(png []byte)
	SetTooltip(text string)
	SetMenu(items []MenuItem)
}

// Reconnect is the fixed wait between attempts to reach the daemon.
const Reconnect = 2 * time.Second

// MaxMenuAlerts is how many alerts the menu lists. The rest are counted on one line.
const MaxMenuAlerts = 15

// Tray joins one daemon to one UI and one notifier.
type Tray struct {
	c      *client.Client
	n      notify.Notifier
	ui     UI
	now    func() time.Time
	open   func(url string) error
	onQuit func()

	mu        sync.Mutex
	alerts    map[string]alert.Alert
	paused    time.Time
	connErr   string
	connected bool
	shown     map[string]bool
	lastView  string
	// lastPop is the latest NotifiedAt that this tray read.
	lastPop time.Time
	synced  bool
	// reshow are the alerts whose notifications the tray that this replaced had on screen.
	reshow map[string]bool
}

// New makes a tray. onQuit runs when the user picks Quit.
func New(c *client.Client, n notify.Notifier, ui UI, onQuit func()) *Tray {
	return &Tray{
		c: c, n: n, ui: ui, now: time.Now, open: openURL, onQuit: onQuit,
		alerts: map[string]alert.Alert{},
		shown:  map[string]bool{},
	}
}

func openURL(url string) error {
	cmd := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmd = "open"
	}
	return exec.Command(cmd, url).Start()
}

// Run follows the daemon until ctx ends. A lost connection shows on the
// icon, and the tray tries again every Reconnect, forever.
func (t *Tray) Run(ctx context.Context) {
	t.render()
	go t.handleActions(ctx)
	for {
		err := t.c.Events(ctx, t.handle)
		if ctx.Err() != nil {
			return
		}
		t.mu.Lock()
		t.connected = false
		t.connErr = err.Error()
		t.mu.Unlock()
		slog.Error("lost the daemon; retrying", "daemon", t.c.Name, "every", Reconnect, "err", err)
		t.render()
		select {
		case <-ctx.Done():
			return
		case <-time.After(Reconnect):
		}
	}
}

func (t *Tray) handleActions(ctx context.Context) {
	ch := t.n.Actions()
	for {
		select {
		case <-ctx.Done():
			return
		case a, ok := <-ch:
			if !ok {
				return
			}
			t.act(ctx, a)
		}
	}
}

func (t *Tray) act(ctx context.Context, a notify.Action) {
	if choice, ok := strings.CutPrefix(a.Name, notify.ChoicePrefix); ok {
		t.do(func() error { _, err := t.c.Answer(ctx, a.AlertID, choice); return err }, "answer "+a.AlertID)
		return
	}
	switch a.Name {
	case notify.ActionAck:
		t.do(func() error { _, err := t.c.Ack(ctx, a.AlertID); return err }, "ack "+a.AlertID)
	case notify.ActionOpen, notify.ActionDefault:
		t.mu.Lock()
		url := t.alerts[a.AlertID].URL
		t.mu.Unlock()
		if url != "" {
			t.do(func() error { return t.open(url) }, "open "+url)
		}
	}
}

// do runs a user action. A failure goes to the log and to a notification,
// because the user clicked and expects something to happen.
func (t *Tray) do(f func() error, what string) {
	err := f()
	if err == nil {
		return
	}
	slog.Error("tray action failed", "action", what, "err", err)
	_ = t.n.Show(alert.Alert{ID: "beacon/tray/error", Title: "beacon: " + what + " failed", Body: err.Error(), Severity: alert.Banner})
}

func (t *Tray) handle(name string, data []byte) {
	switch name {
	case "snapshot":
		var st server.State
		if err := json.Unmarshal(data, &st); err != nil {
			slog.Error("bad snapshot from daemon", "err", err)
			return
		}
		t.snapshot(st)
	case "pause":
		var p struct {
			PausedUntil time.Time `json:"paused_until"`
		}
		if err := json.Unmarshal(data, &p); err != nil {
			slog.Error("bad pause event from daemon", "err", err)
			return
		}
		t.mu.Lock()
		t.paused = p.PausedUntil
		t.mu.Unlock()
	default:
		var ev alert.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			slog.Error("bad event from daemon", "event", name, "err", err)
			return
		}
		t.event(ev)
	}
	t.render()
}

// snapshot replaces the state after a (re)connect. An alert that stays up and
// is still firing and unseen pops again, because this process may have missed
// it. An alert that the daemon popped while this tray was away pops too, as
// a banner sent while the daemon restarts in place. A notification for an
// alert that is no longer firing goes away.
func (t *Tray) snapshot(st server.State) {
	now := t.now()
	t.mu.Lock()
	t.alerts = map[string]alert.Alert{}
	for _, a := range st.Alerts {
		t.alerts[a.ID] = a
	}
	t.paused = st.PausedUntil
	t.connected = true
	t.connErr = ""
	var pop []alert.Alert
	var retract []string
	missed := func(a alert.Alert) bool { return t.synced && a.NotifiedAt.After(t.lastPop) }
	for _, a := range st.Alerts {
		if a.State == alert.Firing && (stays(a) || missed(a) || t.reshow[a.ID]) && !a.Silenced(now) && now.After(st.PausedUntil) && !t.shown[a.ID] {
			pop = append(pop, a)
		}
	}
	for _, a := range st.Alerts {
		t.seenPop(a)
	}
	t.synced = true
	t.reshow = nil
	for id := range t.shown {
		if a, ok := t.alerts[id]; !ok || a.State != alert.Firing || a.Silenced(now) {
			retract = append(retract, id)
		}
	}
	t.mu.Unlock()
	for _, id := range retract {
		t.retract(id)
	}
	for _, a := range pop {
		t.show(a)
	}
}

func (t *Tray) event(ev alert.Event) {
	a := ev.Alert
	now := t.now()
	t.mu.Lock()
	if ev.Kind == alert.EvRemove {
		delete(t.alerts, a.ID)
	} else {
		t.alerts[a.ID] = a
	}
	t.seenPop(a)
	t.mu.Unlock()
	switch {
	case ev.Kind == alert.EvNotify:
		t.show(a)
	case ev.Kind == alert.EvResolve && ev.Note == alert.NoteExpired && t.selfTimed(a):
		// The card ends on its own clock, and the pointer may hold it.
		t.mu.Lock()
		delete(t.shown, a.ID)
		t.mu.Unlock()
	case ev.Kind == alert.EvResolve, ev.Kind == alert.EvRemove,
		a.State == alert.Acked, a.Silenced(now):
		t.retract(a.ID)
	default:
		t.redraw(a)
	}
}

// selfTimed reports whether the notifier takes the notification of a down by itself.
func (t *Tray) selfTimed(a alert.Alert) bool {
	s, ok := t.n.(notify.SelfTimer)
	return ok && s.SelfTimed(a)
}

// seenPop moves lastPop up to the pop of a. The caller holds t.mu.
func (t *Tray) seenPop(a alert.Alert) {
	if a.NotifiedAt.After(t.lastPop) {
		t.lastPop = a.NotifiedAt
	}
}

// redraw sends a change of an alert that is on screen to a notifier that
// draws in place. That is how a progress bar moves.
func (t *Tray) redraw(a alert.Alert) {
	u, ok := t.n.(notify.Updater)
	t.mu.Lock()
	shown := t.shown[a.ID]
	t.mu.Unlock()
	if !ok || !shown {
		return
	}
	if err := u.Update(a); err != nil {
		slog.Error("notification update failed", "alert", a.ID, "err", err)
	}
}

func (t *Tray) show(a alert.Alert) {
	if err := t.n.Show(a); err != nil {
		slog.Error("notification failed", "alert", a.ID, "err", err)
		return
	}
	t.mu.Lock()
	t.shown[a.ID] = true
	t.mu.Unlock()
}

func (t *Tray) retract(id string) {
	t.mu.Lock()
	had := t.shown[id]
	delete(t.shown, id)
	t.mu.Unlock()
	if !had {
		return
	}
	if err := t.n.Retract(id); err != nil {
		slog.Error("retract failed", "alert", id, "err", err)
	}
}

// view is everything the icon and menu show. The UI updates only when it
// changes, so a steady state never redraws the icon.
type view struct {
	connected bool
	connErr   string
	paused    time.Time
	active    []alert.Alert
	tasks     []alert.Alert
	firing    int
	acked     int
	top       alert.Severity
}

func (t *Tray) view() view {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	v := view{connected: t.connected, connErr: t.connErr, top: -1}
	if now.Before(t.paused) {
		v.paused = t.paused
	}
	for _, a := range t.alerts {
		if !a.Active() || a.Severity == alert.Log {
			continue
		}
		if a.Progress != nil {
			v.tasks = append(v.tasks, a)
			continue
		}
		v.active = append(v.active, a)
		if a.State == alert.Firing && !a.Silenced(now) {
			v.firing++
			if a.Severity > v.top {
				v.top = a.Severity
			}
		} else {
			v.acked++
		}
	}
	alert.Sort(v.active)
	alert.Sort(v.tasks)
	return v
}

func (v view) key() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%d|", v.connected, v.connErr, v.paused.Unix())
	for _, a := range v.active {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%d,%s,%q;", a.ID, a.State, a.Severity, a.Title, a.SilencedUntil.Unix(), a.URL, a.Choices)
	}
	for _, a := range v.tasks {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%d;", a.ID, a.Title, a.Body, a.URL, *a.Progress)
	}
	return b.String()
}

func (v view) icon() IconSpec {
	switch {
	case !v.connected:
		return IconSpec{Fill: colorQuiet, Ring: true, Label: "!"}
	case v.firing > 0:
		fill := colorBadge
		switch v.top {
		case alert.Page:
			fill = colorPage
		case alert.Banner:
			fill = colorBanner
		}
		return IconSpec{Fill: fill, Label: countLabel(v.firing)}
	case len(v.tasks) > 0:
		return IconSpec{Fill: colorBadge, Ring: true, Label: taskLabel(v.tasks)}
	case v.acked > 0:
		return IconSpec{Fill: colorQuiet, Label: countLabel(v.acked)}
	}
	return IconSpec{Fill: colorClear, Ring: true}
}

func (v view) summary() string {
	var parts []string
	if v.firing > 0 {
		parts = append(parts, fmt.Sprintf("%d firing", v.firing))
	}
	if v.acked > 0 {
		parts = append(parts, fmt.Sprintf("%d acked or silenced", v.acked))
	}
	if n := len(v.tasks); n > 0 {
		parts = append(parts, fmt.Sprintf("%d in progress", n))
	}
	if len(parts) == 0 {
		return "All clear"
	}
	return strings.Join(parts, " · ")
}

func (t *Tray) render() {
	v := t.view()
	k := v.key()
	t.mu.Lock()
	same := k == t.lastView
	t.lastView = k
	t.mu.Unlock()
	if same {
		return
	}
	t.ui.SetIcon(RenderIcon(v.icon()))
	tip := "beacon (" + t.c.Name + "): " + v.summary()
	if !v.connected {
		tip = "beacon: cannot reach the daemon (" + t.c.Name + "); retrying"
	}
	t.ui.SetTooltip(tip)
	t.ui.SetMenu(t.menu(v))
}

var severityMark = map[alert.Severity]string{alert.Page: "🔴", alert.Banner: "🟠", alert.Badge: "🔵", alert.Log: "⚪"}

func (t *Tray) menu(v view) []MenuItem {
	ctx := context.Background()
	var items []MenuItem
	if !v.connected {
		msg := "Cannot reach the daemon (" + t.c.Name + ")"
		items = append(items, MenuItem{Title: msg, Disabled: true})
		if v.connErr != "" {
			items = append(items, MenuItem{Title: trim(v.connErr, 80), Disabled: true})
		}
	} else {
		items = append(items, MenuItem{Title: v.summary(), Disabled: true})
	}
	if !v.paused.IsZero() {
		items = append(items, MenuItem{Title: "Notifications paused until " + v.paused.Local().Format("15:04"), Disabled: true})
	}
	items = append(items, t.taskItems(v.tasks)...)
	now := t.now()
	shown := v.active
	if len(shown) > MaxMenuAlerts {
		shown = shown[:MaxMenuAlerts]
	}
	if len(shown) > 0 {
		items = append(items, MenuItem{Separator: true})
	}
	for _, a := range shown {
		id := a.ID
		label := severityMark[a.Severity] + " " + trim(a.Title, 60)
		switch {
		case a.Silenced(now):
			label += " (silenced)"
		case a.State == alert.Acked:
			label += " (acked)"
		}
		var sub []MenuItem
		sub = append(sub, MenuItem{Title: id, Disabled: true})
		if a.Body != "" {
			sub = append(sub, MenuItem{Title: trim(a.Body, 80), Disabled: true})
		}
		if a.URL != "" {
			url := a.URL
			sub = append(sub, MenuItem{Title: "Open link", OnClick: func() { t.do(func() error { return t.open(url) }, "open "+url) }})
		}
		for _, choice := range a.Choices {
			sub = append(sub, MenuItem{Title: choice, OnClick: func() {
				t.do(func() error { _, err := t.c.Answer(ctx, id, choice); return err }, "answer "+id)
			}})
		}
		if a.State == alert.Firing {
			sub = append(sub, MenuItem{Title: "Ack", OnClick: func() { t.do(func() error { _, err := t.c.Ack(ctx, id); return err }, "ack "+id) }})
		}
		if a.Silenced(now) {
			sub = append(sub, MenuItem{Title: "Unsilence", OnClick: func() { t.do(func() error { _, err := t.c.Unsilence(ctx, id); return err }, "unsilence "+id) }})
		} else {
			for _, d := range []struct{ label, dur string }{{"Silence 1 hour", "1h"}, {"Silence 1 day", "24h"}} {
				sub = append(sub, MenuItem{Title: d.label, OnClick: func() {
					t.do(func() error { _, err := t.c.Silence(ctx, id, d.dur); return err }, "silence "+id)
				}})
			}
		}
		sub = append(sub, MenuItem{Title: "Resolve", OnClick: func() { t.do(func() error { _, err := t.c.Resolve(ctx, id); return err }, "resolve "+id) }})
		items = append(items, MenuItem{Title: label, Children: sub})
	}
	if extra := len(v.active) - len(shown); extra > 0 {
		items = append(items, MenuItem{Title: fmt.Sprintf("… and %d more (beacon list)", extra), Disabled: true})
	}
	items = append(items, MenuItem{Separator: true})
	if v.paused.IsZero() {
		items = append(items, MenuItem{Title: "Pause notifications for 1 hour", OnClick: func() {
			t.do(func() error { _, err := t.c.Pause(ctx, "1h"); return err }, "pause")
		}})
	} else {
		items = append(items, MenuItem{Title: "Resume notifications", OnClick: func() {
			t.do(func() error { _, err := t.c.Pause(ctx, "0"); return err }, "resume")
		}})
	}
	items = append(items,
		MenuItem{Title: "Reload config", OnClick: func() { t.do(func() error { return t.c.Reload(ctx) }, "reload config") }},
		MenuItem{Title: "Quit tray", OnClick: t.onQuit},
	)
	return items
}

func trim(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

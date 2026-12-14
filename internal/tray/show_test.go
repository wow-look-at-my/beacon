package tray

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/notify"
)

// timedNotifier is a fake notifier that takes down a card with a show time by itself.
type timedNotifier struct{ *fakeNotifier }

func (n timedNotifier) SelfTimed(a alert.Alert) bool { return a.Show > 0 }

// popThenResolve shows a on a fresh tray, then resolves it with note. It
// returns the tray and how many retracts the notifier saw.
func popThenResolve(n notify.Notifier, a alert.Alert, note string) (*Tray, int) {
	tr := New(nil, n, &fakeUI{}, func() {})
	tr.event(alert.Event{Kind: alert.EvNotify, Alert: a})
	a.State = alert.Resolved
	tr.event(alert.Event{Kind: alert.EvResolve, Alert: a, Note: note})
	var f *fakeNotifier
	switch n := n.(type) {
	case *fakeNotifier:
		f = n
	case timedNotifier:
		f = n.fakeNotifier
	}
	_, retracted := f.counts()
	return tr, retracted
}

func TestAnExpiredAlertWithAShowTimeKeepsItsCard(t *testing.T) {
	saved := alert.Alert{ID: "emit/event/saved", Title: "saved", Severity: alert.Banner, State: alert.Firing, Show: 5 * time.Second}
	fresh := func() *fakeNotifier { return &fakeNotifier{actions: make(chan notify.Action)} }

	tr, retracted := popThenResolve(timedNotifier{fresh()}, saved, alert.NoteExpired)
	assert.Zero(t, retracted, "the card ends on its own clock")
	tr.mu.Lock()
	assert.NotContains(t, tr.shown, saved.ID, "the tray forgets the card")
	tr.mu.Unlock()

	_, retracted = popThenResolve(fresh(), saved, alert.NoteExpired)
	assert.Equal(t, 1, retracted, "a notifier with no clock of its own has the card retracted")

	_, retracted = popThenResolve(timedNotifier{fresh()}, saved, "resolved by hand")
	assert.Equal(t, 1, retracted, "a resolve by hand always retracts")

	plain := saved
	plain.Show = 0
	_, retracted = popThenResolve(timedNotifier{fresh()}, plain, alert.NoteExpired)
	assert.Equal(t, 1, retracted, "an alert with no show time is retracted when it expires")
}

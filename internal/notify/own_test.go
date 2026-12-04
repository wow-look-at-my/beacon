package notify

import (
	"image"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/popup"
	"github.com/wow-look-at-my/beacon/internal/popup/popuptest"
)

func labels(c popup.Content) []string {
	var out []string
	for _, b := range c.Buttons {
		out = append(out, b.Label+"="+b.Action)
	}
	return out
}

func TestCardForEachKindOfAlert(t *testing.T) {
	page := alert.Alert{Title: "disk full", Body: "sda1", URL: "https://x", Severity: alert.Page}
	c := cardFor(page)
	assert.Equal(t, ownAccent[alert.Page], c.Accent)
	assert.Equal(t, []string{"Open link=open", "Ack=ack"}, labels(c))
	assert.Nil(t, c.Bar)
	assert.Zero(t, cardTime(page), "a page stays until somebody acts")

	q := alert.Alert{Title: "allow it?", Severity: alert.Banner, Choices: []string{"Allow", "Deny"}}
	assert.Equal(t, []string{"Allow=choice:Allow", "Deny=choice:Deny"}, labels(cardFor(q)), "a question has its choices and no Ack")
	assert.Zero(t, cardTime(q), "a question stays until it has its answer")

	work := alert.Alert{Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Done: 12, Total: 40}}
	c = cardFor(work)
	assert.Equal(t, &popup.Bar{Fraction: 0.3, Known: true, Text: "12/40 (30%)"}, c.Bar)
	assert.Empty(t, c.Buttons, "work that runs has nothing to ack")
	assert.Zero(t, cardTime(work), "work that runs stays until it is done")
	work.Progress = &alert.Progress{}
	assert.Equal(t, &popup.Bar{}, cardFor(work).Bar)

	assert.Equal(t, BannerTime, cardTime(alert.Alert{Title: "saved", Severity: alert.Banner}))
}

func TestOwnNotifierShowsClicksAndRetracts(t *testing.T) {
	u := popuptest.Start(t)
	n, err := New(KindOwn)
	require.NoError(t, err)
	defer n.Close()
	assert.Contains(t, n.Describe(), "beacon draws")
	_, isUpdater := n.(Updater)
	require.True(t, isUpdater)

	q := alert.Alert{ID: "emit/event/q", Title: "allow it?", Body: "rm -rf build", Severity: alert.Page, Choices: []string{"Allow", "Deny"}}
	require.NoError(t, n.Show(q))
	wins := u.Windows()
	require.Len(t, wins, 1, "one alert is one window")
	var fr image.Rectangle
	for _, r := range wins {
		fr = r
	}
	assert.Equal(t, popuptest.Screen.X-8, fr.Max.X, "the card is in the top right corner")

	// The buttons are on the last row. Allow is the first one from the left.
	u.Click(image.Pt(fr.Min.X+20, fr.Max.Y-14))
	select {
	case a := <-n.Actions():
		assert.Equal(t, Action{AlertID: q.ID, Name: ChoicePrefix + "Allow"}, a)
	case <-time.After(5 * time.Second):
		t.Fatal("the click on Allow did not arrive")
	}

	u.Click(fr.Min.Add(image.Pt(60, 12)))
	select {
	case a := <-n.Actions():
		assert.Equal(t, Action{AlertID: q.ID, Name: ActionDefault}, a, "a click on the card itself is the default action")
	case <-time.After(5 * time.Second):
		t.Fatal("the click on the card did not arrive")
	}

	work := alert.Alert{ID: "emit/event/build", Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Total: 40}}
	require.NoError(t, n.(Updater).Update(work))
	assert.Len(t, u.Windows(), 1, "an update makes no card for an alert that has none")
	require.NoError(t, n.Show(work))
	require.Len(t, u.Windows(), 2)

	require.NoError(t, n.Retract(q.ID))
	require.NoError(t, n.Retract(q.ID), "a second retract does nothing")
	assert.Len(t, u.Windows(), 1)

	// The cross is in the top right corner of the card. It hides the card and sends no action.
	var left image.Rectangle
	for _, r := range u.Windows() {
		left = r
	}
	u.Click(image.Pt(left.Max.X-8-7, left.Min.Y+8+7))
	require.Eventually(t, func() bool { return len(u.Windows()) == 0 }, 5*time.Second, 10*time.Millisecond)
	select {
	case a := <-n.Actions():
		t.Fatalf("the cross sent an action: %+v", a)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestKinds(t *testing.T) {
	_, err := New("loud")
	require.ErrorContains(t, err, `unknown notifier "loud"`)

	t.Setenv("DISPLAY", "")
	_, err = New(KindOwn)
	require.Error(t, err, "own cards with no X display fail and say so")
}

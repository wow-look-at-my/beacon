package notify

import (
	"image"
	"runtime"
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
	assert.Equal(t, []string{"Ack=ack"}, labels(c), "a click on the card opens the link: there is no button for it")
	assert.Nil(t, c.Bar)
	assert.Zero(t, cardTime(page), "a page stays until somebody acts")

	q := alert.Alert{Title: "allow it?", Severity: alert.Banner, Choices: []string{"Allow", "Deny"}}
	assert.Equal(t, []string{"Allow=choice:Allow", "Deny=choice:Deny"}, labels(cardFor(q)), "a question has its choices and no Ack")
	assert.Zero(t, cardTime(q), "a question stays until it has its answer")

	work := alert.Alert{Title: "Building", Severity: alert.Banner, Progress: &alert.Progress{Done: 12, Total: 40}}
	c = cardFor(work)
	assert.Equal(t, &popup.Bar{Fraction: 0.3, Known: true}, c.Bar)
	assert.Equal(t, "12/40 (30%)", c.Note, "the title row says how far the work is")
	assert.Empty(t, c.Buttons, "work that runs has nothing to ack")
	assert.Zero(t, cardTime(work), "work that runs stays until it is done")
	work.Progress = &alert.Progress{}
	c = cardFor(work)
	assert.Equal(t, &popup.Bar{}, c.Bar)
	assert.Empty(t, c.Note, "work with no known end has no note")

	over := alert.Alert{Title: "Building ABORTED", Body: "3m left · step 4", Severity: alert.Banner, Progress: &alert.Progress{Done: 12, Total: 40, Ended: true}}
	c = cardFor(over)
	assert.True(t, c.Dim, "work that is over has a dim card")
	assert.Nil(t, c.Bar, "work that is over has no bar")
	assert.Empty(t, c.Note)
	assert.Equal(t, over.Body, c.Body)
	assert.Empty(t, c.Buttons)
	assert.Equal(t, BannerTime, cardTime(over), "the card of work that is over goes by itself")
	assert.Equal(t, endedAccent[""], c.Accent, "work that is over does not take the color of its severity")
	over.Severity = alert.Page
	assert.Equal(t, BannerTime, cardTime(over), "also at page severity")
	assert.Equal(t, endedAccent[""], cardFor(over).Accent)
	over.Progress = &alert.Progress{Ended: true, Result: alert.Succeeded}
	c = cardFor(over)
	assert.Equal(t, endedAccent[alert.Succeeded], c.Accent, "work that succeeded is green")
	assert.True(t, c.Dim)
	over.Progress = &alert.Progress{Ended: true, Result: alert.Failed}
	c = cardFor(over)
	assert.Equal(t, endedAccent[alert.Failed], c.Accent, "work that failed is red")
	assert.False(t, c.Dim, "work that failed keeps a strong title")
	assert.NotEqual(t, endedAccent[alert.Succeeded], ownAccent[alert.Banner])
	over.Show = time.Minute
	assert.Equal(t, time.Minute, cardTime(over), "a show time wins")
	assert.False(t, cardFor(work).Dim)

	sdk := alert.Alert{Title: "unreal-engine-sdk #102", Body: "building · 22m left · UNREAL-ENGINE-SDK/ref=511bda9f", URL: "https://x", Severity: alert.Banner, Progress: &alert.Progress{Total: 100}}
	c = cardFor(sdk)
	assert.Equal(t, "22m left · 0%", c.Note, "the time left moves from the body to the title row")
	assert.Equal(t, "building · UNREAL-ENGINE-SDK/ref=511bda9f", c.Body)
	assert.Empty(t, c.Buttons)
	sdk.Body = "22m left"
	c = cardFor(sdk)
	assert.Equal(t, "22m left · 0%", c.Note)
	assert.Empty(t, c.Body)

	note := alert.Alert{Title: "milk", Body: "one carton · none left", Severity: alert.Banner}
	assert.Equal(t, note.Body, cardFor(note).Body, "the body of an alert that is no work stays whole")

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

	// A closed card takes no click. Ctrl with the pointer on it opens it.
	u.Click(fr.Min.Add(image.Pt(60, 12)))
	select {
	case a := <-n.Actions():
		t.Fatalf("a click on a closed card sent an action: %+v", a)
	case <-time.After(200 * time.Millisecond):
	}
	closed := fr
	u.Ctrl(true)
	require.Eventually(t, func() bool {
		for _, r := range u.Windows() {
			fr = r
		}
		return fr.Dy() > closed.Dy()
	}, 5*time.Second, 10*time.Millisecond, "the card did not open")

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

	u.Ctrl(false)
	u.Move(image.Pt(5, 700))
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
	u.Move(image.Pt(left.Max.X-8-7, left.Min.Y+8+7))
	u.Ctrl(true)
	require.Eventually(t, func() bool {
		return u.Under() != 0
	}, 5*time.Second, 10*time.Millisecond, "the card did not open")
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
	n, err := New(KindOwn)
	if runtime.GOOS == "darwin" {
		require.NoError(t, err, "a Mac draws the cards in its own panels and needs no X display")
		assert.Contains(t, n.Describe(), "panels")
		require.NoError(t, n.Close())
		return
	}
	require.Error(t, err, "own cards with no X display fail and say so")
}

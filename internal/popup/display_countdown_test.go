package popup

import (
	"errors"
	"image"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var saved = Content{Accent: accent, Title: "saved"}

// off is a point on no card.
var off = image.Pt(5, 700)

// clockOn gives the display a clock that moves only when the test moves it.
func clockOn(d *Display) *time.Time {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return at }
	return &at
}

// tick moves the clock by step and polls with the pointer on no card.
func tick(t *testing.T, d *Display, f *fake, now *time.Time, step time.Duration) {
	t.Helper()
	*now = now.Add(step)
	f.point(t, d, off, false)
}

func (d *Display) barOf(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cards[id].barPx
}

func TestTheCountdownBarPaintsOnlyWhenItMoves(t *testing.T) {
	d, f := fakeDisplay(t)
	now := clockOn(d)
	require.NoError(t, d.Show("c", saved, 4*time.Second))
	w := d.idOf("c")
	assert.Equal(t, 1, f.win(w).paints)
	assert.Equal(t, cardWidth, d.barOf("c"), "a new card has a full bar")

	tick(t, d, f, now, time.Millisecond)
	assert.Equal(t, 1, f.win(w).paints, "a poll that moves the bar by no pixel paints nothing")

	tick(t, d, f, now, 2*time.Second-time.Millisecond)
	assert.Equal(t, 2, f.win(w).paints)
	assert.Equal(t, cardWidth/2, d.barOf("c"))
	last := f.win(w).last
	bottom := last.Bounds().Max.Y - 1
	assert.Equal(t, accent, last.RGBAAt(cardWidth/2-1, bottom))
	assert.Equal(t, colBorder, last.RGBAAt(cardWidth/2, bottom))

	tick(t, d, f, now, time.Second)
	assert.Equal(t, 3, f.win(w).paints, "the paint count goes up as the bar gets shorter")
	assert.Equal(t, cardWidth/4, d.barOf("c"))
}

func TestThePointerHoldsACardAndThenItLingers(t *testing.T) {
	d, f := fakeDisplay(t)
	now := clockOn(d)
	require.NoError(t, d.Show("h", saved, 2*time.Second))
	w := d.idOf("h")
	tick(t, d, f, now, time.Second)
	require.Equal(t, cardWidth/2, d.barOf("h"))

	on := f.win(w).rect.Min.Add(image.Pt(3, 3))
	f.point(t, d, on, false)
	assert.False(t, f.win(w).input, "the pointer alone does not open the card")
	assert.Equal(t, cardWidth, d.barOf("h"), "the bar goes back to full")
	last := f.win(w).last
	assert.Equal(t, accent, last.RGBAAt(cardWidth-1, last.Bounds().Max.Y-1))
	paints := f.win(w).paints

	*now = now.Add(time.Hour)
	f.point(t, d, on, false)
	assert.True(t, d.Has("h"), "the pointer holds the card past its end")
	assert.Equal(t, paints, f.win(w).paints, "a held card does not paint again")

	f.point(t, d, off, false)
	assert.True(t, d.Has("h"))
	assert.Equal(t, cardWidth, d.barOf("h"))
	tick(t, d, f, now, HoverLinger/2)
	assert.Equal(t, cardWidth/2, d.barOf("h"), "the bar runs over the linger")
	tick(t, d, f, now, HoverLinger/2-time.Millisecond)
	assert.True(t, d.Has("h"))
	tick(t, d, f, now, time.Millisecond)
	assert.False(t, d.Has("h"), "the card goes exactly HoverLinger after the pointer leaves")
}

func TestAnOpenCardIsHeld(t *testing.T) {
	d, f := fakeDisplay(t)
	now := clockOn(d)
	require.NoError(t, d.Show("o", ask, time.Second))
	f.open(t, d, "o")
	on := f.win(d.idOf("o")).rect.Min.Add(image.Pt(3, 3))
	*now = now.Add(time.Minute)
	f.point(t, d, on, true)
	assert.True(t, d.Has("o"))
	assert.True(t, f.win(d.idOf("o")).input, "the card is still open")
	assert.Equal(t, cardWidth, d.barOf("o"))
	f.point(t, d, off, true)
	tick(t, d, f, now, HoverLinger)
	assert.False(t, d.Has("o"))
}

func TestACardWithNoRoomLosesNoTime(t *testing.T) {
	d, f := fakeDisplay(t)
	now := clockOn(d)
	n := screen.Dy()/Layout(ask, d.fonts, false).Size.Y + 2
	ids := make([]string, n)
	for i := range ids {
		ids[i] = string(rune('a' + i))
		require.NoError(t, d.Show(ids[i], ask, 0))
	}
	last := ids[n-1]
	require.NoError(t, d.Show(last, ask, 2*time.Second))
	require.False(t, f.win(d.idOf(last)).shown)
	assert.Equal(t, pollEvery, d.pace(), "a countdown off the screen does not run")

	tick(t, d, f, now, time.Hour)
	assert.True(t, d.Has(last), "a card that waits for room does not lose time")
	for _, id := range ids[:n-1] {
		if f.win(d.idOf(last)).shown {
			break
		}
		d.Hide(id)
	}
	require.True(t, f.win(d.idOf(last)).shown)
	tick(t, d, f, now, 2*time.Second-time.Millisecond)
	assert.True(t, d.Has(last))
	tick(t, d, f, now, time.Millisecond)
	assert.False(t, d.Has(last), "its clock runs once it is on the screen")
}

func TestACardEndsWhenThePointerCannotBeRead(t *testing.T) {
	d, f := fakeDisplay(t)
	now := clockOn(d)
	require.NoError(t, d.Show("c", saved, time.Second))
	f.failPtr = errors.New("gone")
	*now = now.Add(time.Second)
	require.ErrorContains(t, d.poll(), "gone")
	assert.False(t, d.Has("c"))
}

func TestThePaceIsFastOnlyWhileACountdownRuns(t *testing.T) {
	d, f := fakeDisplay(t)
	clockOn(d)
	assert.Equal(t, pollEvery, d.pace())
	require.NoError(t, d.Show("stays", saved, 0))
	assert.Equal(t, pollEvery, d.pace(), "a card with no time needs no frames")
	require.NoError(t, d.Show("c", saved, time.Second))
	assert.Equal(t, frameEvery, d.pace())
	f.point(t, d, f.win(d.idOf("c")).rect.Min.Add(image.Pt(3, 3)), false)
	assert.Equal(t, pollEvery, d.pace(), "a held card's clock stands still")
	f.point(t, d, off, false)
	assert.Equal(t, frameEvery, d.pace())
	d.Hide("c")
	assert.Equal(t, pollEvery, d.pace())
}

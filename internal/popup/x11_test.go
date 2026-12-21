package popup

import (
	"image"
	"runtime"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/popup/popuptest"
)

var (
	screenW = popuptest.Screen.X
	screenH = popuptest.Screen.Y
)

// rig is a private X server, the Display under test, and a second connection
// that plays the person: it moves the pointer and clicks.
type rig struct {
	t    *testing.T
	d    *Display
	u    *popuptest.User
	user *xgb.Conn
	root xproto.Window
}

func newRig(t *testing.T) *rig {
	u := popuptest.Start(t)
	d, err := Open()
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	return &rig{t: t, d: d, u: u, user: u.Conn, root: u.Root}
}

// frame is where the window of a card is on the screen.
func (r *rig) frame(id string) image.Rectangle {
	r.d.mu.Lock()
	w := r.d.cards[id]
	r.d.mu.Unlock()
	require.NotNil(r.t, w, "no card for %s", id)
	g, err := xproto.GetGeometry(r.user, xproto.Drawable(w.win)).Reply()
	require.NoError(r.t, err)
	return image.Rect(int(g.X), int(g.Y), int(g.X)+int(g.Width), int(g.Y)+int(g.Height))
}

func (r *rig) hit(id string, i int) image.Rectangle {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.cards[id].card.Hits[i].Rect
}

func (r *rig) click(p image.Point) { r.u.Click(p) }

func (r *rig) isOpen(id string) bool {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	w := r.d.cards[id]
	return w != nil && w.open
}

// open puts the pointer on the card of id and holds Ctrl until the card opens.
func (r *rig) open(id string) {
	r.u.Move(r.frame(id).Min.Add(image.Pt(3, 3)))
	r.u.Ctrl(true)
	require.Eventually(r.t, func() bool { return r.isOpen(id) }, 5*time.Second, 10*time.Millisecond, "the card of %s did not open", id)
}

func (r *rig) next(wait time.Duration) (Click, bool) {
	select {
	case c := <-r.d.Clicks():
		return c, true
	case <-time.After(wait):
		return Click{}, false
	}
}

// pixel reads one pixel of the card window, as the X server holds it.
func (r *rig) pixel(id string, p image.Point) [3]byte {
	r.d.mu.Lock()
	win := r.d.cards[id].win
	r.d.mu.Unlock()
	img, err := xproto.GetImage(r.user, xproto.ImageFormatZPixmap, xproto.Drawable(win), int16(p.X), int16(p.Y), 1, 1, 0xffffffff).Reply()
	require.NoError(r.t, err)
	return [3]byte{img.Data[2], img.Data[1], img.Data[0]}
}

var question = Content{Accent: accent, Title: "allow it?", Body: "rm -rf build", Buttons: []Button{{"Allow", "choice:Allow"}, {"Deny", "choice:Deny"}}}

func TestCardIsAnExactWindowInTheTopRightCorner(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.d.Show("q", question, 0))
	fr := r.frame("q")
	card := Layout(question, r.d.fonts, false)
	assert.Equal(t, card.Size, fr.Size(), "the window is as large as the closed card and no larger")
	assert.Equal(t, screenW-edgeMargin, fr.Max.X)
	assert.Equal(t, edgeMargin, fr.Min.Y)

	r.d.mu.Lock()
	win := r.d.cards["q"].win
	r.d.mu.Unlock()
	attr, err := xproto.GetWindowAttributes(r.user, xproto.Window(win)).Reply()
	require.NoError(t, err)
	assert.True(t, attr.OverrideRedirect, "no window manager adds a frame or a margin")
	assert.Equal(t, byte(xproto.MapStateViewable), attr.MapState)

	assert.Equal(t, [3]byte{colBorder.R, colBorder.G, colBorder.B}, r.pixel("q", image.Pt(0, card.Size.Y/2)), "the border is on the screen")
	assert.Equal(t, [3]byte{colBack.R, colBack.G, colBack.B}, r.pixel("q", image.Pt(3, card.Size.Y-3)), "the card is painted to its last rows")
}

func TestClicksLandWithPixelAccuracy(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.d.Show("q", question, 0))
	closed := r.frame("q")

	r.click(closed.Min.Add(image.Pt(3, 3)))
	assert.Equal(t, xproto.Window(0), r.u.Under(), "the pointer on a closed card is on what is under the card")
	_, ok := r.next(300 * time.Millisecond)
	assert.False(t, ok, "a click on a closed card goes through it")
	r.u.Ctrl(true)
	r.u.Move(image.Pt(5, 700))
	time.Sleep(4 * pollEvery)
	assert.False(t, r.isOpen("q"), "Ctrl with the pointer off the card opens nothing")
	r.u.Ctrl(false)

	r.open("q")
	fr := r.frame("q")
	assert.Equal(t, closed.Min, fr.Min, "the card opens in its place")
	assert.Equal(t, Layout(question, r.d.fonts, true).Size, fr.Size(), "the window of an open card is as large as the whole card")
	assert.NotEqual(t, xproto.Window(0), r.u.Under(), "the pointer on an open card is on the card")
	deny := r.hit("q", 2)

	r.click(fr.Min.Add(deny.Min).Add(image.Pt(deny.Dx()/2, deny.Dy()/2)))
	c, ok := r.next(5 * time.Second)
	require.True(t, ok, "a click on a button arrives")
	assert.Equal(t, Click{ID: "q", Action: "choice:Deny"}, c)

	r.click(fr.Min)
	c, ok = r.next(5 * time.Second)
	require.True(t, ok, "the first pixel of the card is the card")
	assert.Equal(t, Click{ID: "q"}, c)

	r.click(image.Pt(fr.Max.X-1, fr.Max.Y-1))
	_, ok = r.next(5 * time.Second)
	require.True(t, ok, "the last pixel of the card is the card")

	for _, outside := range []image.Point{
		{fr.Min.X - 1, fr.Min.Y}, {fr.Min.X, fr.Min.Y - 1}, {fr.Max.X, fr.Max.Y - 1}, {fr.Max.X - 1, fr.Max.Y},
	} {
		r.click(outside)
		under := r.u.Under()
		assert.Equal(t, xproto.Window(0), under, "one pixel beside the card is not the card: %v", outside)
		_, ok = r.next(300 * time.Millisecond)
		assert.False(t, ok, "a click beside the card is not a click on it: %v", outside)
	}
	require.Eventually(t, func() bool { return !r.isOpen("q") }, 5*time.Second, 10*time.Millisecond, "the card closes when the pointer leaves it")
	assert.Equal(t, closed, r.frame("q"))

	r.open("q")
	r.u.Ctrl(false)
	require.Eventually(t, func() bool { return !r.isOpen("q") }, 5*time.Second, 10*time.Millisecond, "the card closes when Ctrl goes up")
}

func TestCardsStackAndCloseUp(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.d.Show("a", question, 0))
	require.NoError(t, r.d.Show("b", Content{Accent: accent, Title: "Building", Note: "30%", Bar: &Bar{Fraction: 0.3, Known: true}}, 0))
	a, b := r.frame("a"), r.frame("b")
	assert.Equal(t, a.Max.Y+stackGap, b.Min.Y, "the second card sits under the first")
	assert.Equal(t, a.Max.X, b.Max.X)

	r.open("a")
	assert.Equal(t, b, r.frame("b"), "the card under an open card does not move")
	assert.True(t, r.frame("a").Overlaps(b), "the open card grows over the card under it")
	r.click(a.Min.Add(r.hit("a", 0).Min).Add(image.Pt(3, 3)))
	c, ok := r.next(5 * time.Second)
	require.True(t, ok)
	assert.Equal(t, Click{ID: "a", Action: ActionClose}, c)
	r.u.Ctrl(false)
	r.d.Hide("a")
	assert.False(t, r.d.Has("a"))
	assert.Equal(t, edgeMargin, r.frame("b").Min.Y, "the card under a closed one moves up")
}

func TestShowAgainRedrawsInPlace(t *testing.T) {
	r := newRig(t)
	work := Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 0.1, Known: true}}
	require.NoError(t, r.d.Show("w", work, 0))
	r.d.mu.Lock()
	first := r.d.cards["w"].win
	size := r.d.cards["w"].card.Size
	r.d.mu.Unlock()
	// The row above the bottom border holds no text.
	probe := image.Pt(size.X*3/4, size.Y-2)
	assert.Equal(t, [3]byte{colBack.R, colBack.G, colBack.B}, r.pixel("w", probe))

	work.Bar = &Bar{Fraction: 0.9, Known: true}
	require.NoError(t, r.d.Show("w", work, 0))
	r.d.mu.Lock()
	second := r.d.cards["w"].win
	r.d.mu.Unlock()
	assert.Equal(t, first, second, "an update keeps the window")
	done := doneColor(accent)
	assert.Equal(t, [3]byte{done.R, done.G, done.B}, r.pixel("w", probe), "the done part of the back moved on the screen")
}

func TestCardWithATimeGoesAwayUnlessItIsOpen(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.d.Show("gone", Content{Accent: accent, Title: "saved"}, 50*time.Millisecond))
	require.Eventually(t, func() bool { return !r.d.Has("gone") }, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, r.d.Show("held", Content{Accent: accent, Title: "saved"}, 400*time.Millisecond))
	r.open("held")
	time.Sleep(900 * time.Millisecond)
	assert.True(t, r.d.Has("held"), "an open card stays up")
	r.u.Move(image.Pt(5, 700))
	require.Eventually(t, func() bool { return !r.d.Has("held") }, HoverLinger+5*time.Second, 20*time.Millisecond)
	r.u.Ctrl(false)

	require.NoError(t, r.d.Show("bar", Content{Accent: accent, Title: "saved"}, time.Minute))
	size := r.frame("bar").Size()
	assert.Equal(t, [3]byte{accent.R, accent.G, accent.B}, r.pixel("bar", image.Pt(3, size.Y-1)), "the countdown strip is on the screen")
}

func TestACardWithNoRoomWaits(t *testing.T) {
	r := newRig(t)
	n := screenH/Layout(question, r.d.fonts, false).Size.Y + 2
	ids := make([]string, n)
	for i := range ids {
		ids[i] = string(rune('a' + i))
		require.NoError(t, r.d.Show(ids[i], question, 0))
	}
	lastShown := func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return r.d.cards[ids[n-1]].mapped
	}
	assert.False(t, lastShown(), "a card that does not fit on the screen is not shown over the edge")
	for _, w := range r.u.Windows() {
		assert.LessOrEqual(t, w.Max.Y, screenH, "no card hangs over the edge")
	}
	gone := 0
	for ; gone < n-1 && !lastShown(); gone++ {
		r.d.Hide(ids[gone])
	}
	assert.True(t, lastShown(), "it shows when the cards above it go")
	assert.Less(t, gone, n-1, "it shows while other cards are still up")
}

func TestOpenNeedsADisplay(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("a Mac draws the cards in AppKit panels and needs no X display")
	}
	t.Setenv("DISPLAY", "")
	_, err := Open()
	require.ErrorContains(t, err, "DISPLAY is not set")
}

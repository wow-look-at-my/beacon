package popup

import (
	"errors"
	"image"
	"sync"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWin is one window of the fake backend.
type fakeWin struct {
	rect   image.Rectangle
	shown  bool
	name   string
	paints int
	last   *image.RGBA
}

// fake is a backend with no window system behind it. It runs on every host.
type fake struct {
	mu      sync.Mutex
	next    winID
	wins    map[winID]*fakeWin
	failNew error
	closed  bool
}

func newFake() *fake { return &fake{wins: map[winID]*fakeWin{}} }

func (f *fake) create(size image.Point, name string) (winID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNew != nil {
		return 0, f.failNew
	}
	f.next++
	f.wins[f.next] = &fakeWin{rect: image.Rectangle{Max: size}, name: name}
	return f.next, nil
}

func (f *fake) place(w winID, r image.Rectangle) {
	f.mu.Lock()
	f.wins[w].rect = r
	f.mu.Unlock()
}

func (f *fake) setShown(w winID, shown bool) {
	f.mu.Lock()
	f.wins[w].shown = shown
	f.mu.Unlock()
}

func (f *fake) destroy(w winID) {
	f.mu.Lock()
	delete(f.wins, w)
	f.mu.Unlock()
}

func (f *fake) paint(w winID, img *image.RGBA) {
	f.mu.Lock()
	f.wins[w].paints++
	f.wins[w].last = img
	f.mu.Unlock()
}

func (f *fake) settle() error { return nil }
func (f *fake) close()        { f.closed = true }

func (f *fake) win(w winID) fakeWin {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fw := f.wins[w]; fw != nil {
		return *fw
	}
	return fakeWin{}
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.wins)
}

var screen = image.Rect(0, 0, 1280, 800)

func fakeDisplay(t *testing.T) (*Display, *fake) {
	f := newFake()
	return newDisplay(f, fonts(t, 1), screen), f
}

func (d *Display) idOf(id string) winID {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cards[id].win
}

func (d *Display) press(id string, p image.Point) {
	w := d.idOf(id)
	d.handle(input{win: w, kind: inMove, at: p})
	d.handle(input{win: w, kind: inPress, at: p})
	d.handle(input{win: w, kind: inRelease, at: p})
}

func clickOf(d *Display) (Click, bool) {
	select {
	case c := <-d.Clicks():
		return c, true
	default:
		return Click{}, false
	}
}

var ask = Content{Accent: accent, Title: "allow it?", Body: "rm -rf build", Buttons: []Button{{"Allow", "choice:Allow"}, {"Deny", "choice:Deny"}}}

func TestDisplayStacksCardsFromTheTopRight(t *testing.T) {
	d, f := fakeDisplay(t)
	require.NoError(t, d.Show("a", ask, 0))
	require.NoError(t, d.Show("b", Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 0.3, Known: true}}, 0))
	a, b := f.win(d.idOf("a")), f.win(d.idOf("b"))
	assert.Equal(t, "beacon: a", a.name)
	assert.True(t, a.shown && b.shown)
	assert.Equal(t, Layout(ask, d.fonts).Size, a.rect.Size(), "the window is as large as the card and no larger")
	assert.Equal(t, image.Pt(screen.Max.X-edgeMargin, edgeMargin), image.Pt(a.rect.Max.X, a.rect.Min.Y))
	assert.Equal(t, a.rect.Max.Y+stackGap, b.rect.Min.Y, "the second card sits under the first")
	assert.Equal(t, 1, a.paints)
	assert.InDelta(t, 1.0, d.Scale(), 0)

	d.Hide("a")
	d.Hide("a")
	assert.False(t, d.Has("a"))
	assert.Equal(t, 1, f.count())
	assert.Equal(t, edgeMargin, f.win(d.idOf("b")).rect.Min.Y, "the card under a closed one moves up")

	require.NoError(t, d.Close())
	assert.True(t, f.closed)
}

func TestDisplayRedrawsInPlace(t *testing.T) {
	d, f := fakeDisplay(t)
	work := Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 0.1, Known: true}}
	require.NoError(t, d.Show("w", work, 0))
	first := d.idOf("w")
	work.Body = "linking"
	work.Bar = &Bar{Fraction: 0.9, Known: true}
	require.NoError(t, d.Show("w", work, 0))
	assert.Equal(t, first, d.idOf("w"), "an update keeps the window")
	w := f.win(first)
	assert.Equal(t, 2, w.paints)
	assert.Equal(t, Layout(work, d.fonts).Size, w.rect.Size(), "the window follows a card that grew")
	assert.Equal(t, 1, f.count())
}

func TestDisplayTurnsInputIntoClicks(t *testing.T) {
	d, f := fakeDisplay(t)
	require.NoError(t, d.Show("q", ask, 0))
	w := d.idOf("q")
	d.mu.Lock()
	deny := d.cards["q"].card.Hits[2].Rect
	cross := d.cards["q"].card.Hits[0].Rect
	size := d.cards["q"].card.Size
	d.mu.Unlock()
	mid := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }

	d.press("q", mid(deny))
	c, ok := clickOf(d)
	require.True(t, ok)
	assert.Equal(t, Click{ID: "q", Action: "choice:Deny"}, c)
	assert.Equal(t, colHover, f.win(w).last.RGBAAt(deny.Min.X+2, deny.Min.Y+2), "the button under the pointer is lit on the screen")

	d.press("q", image.Pt(0, 0))
	c, ok = clickOf(d)
	require.True(t, ok)
	assert.Equal(t, Click{ID: "q"}, c, "a click on the card itself has no action")

	d.press("q", mid(cross))
	c, _ = clickOf(d)
	assert.Equal(t, Click{ID: "q", Action: ActionClose}, c)

	// A press on one button and a release on another is no click.
	d.handle(input{win: w, kind: inPress, at: mid(deny)})
	d.handle(input{win: w, kind: inRelease, at: mid(cross)})
	// A release with no press on this card is no click.
	d.handle(input{win: w, kind: inRelease, at: mid(deny)})
	// A press, then the pointer leaves: the release is no click.
	d.handle(input{win: w, kind: inPress, at: mid(deny)})
	d.handle(input{win: w, kind: inLeave})
	d.handle(input{win: w, kind: inRelease, at: mid(deny)})
	// A release past the edge of the window is no click.
	d.handle(input{win: w, kind: inPress, at: image.Pt(0, 0)})
	d.handle(input{win: w, kind: inRelease, at: image.Pt(size.X, 0)})
	// Input for a window that is gone does nothing.
	d.handle(input{win: w + 99, kind: inPress})
	_, ok = clickOf(d)
	assert.False(t, ok)

	before := f.win(w).paints
	d.handle(input{win: w, kind: inExpose})
	assert.Equal(t, before+1, f.win(w).paints, "an exposed window is painted again")
	d.handle(input{win: w, kind: inMove, at: image.Pt(1, 1)})
	d.handle(input{win: w, kind: inMove, at: image.Pt(2, 2)})
	assert.Equal(t, before+1, f.win(w).paints, "a move that changes nothing paints nothing")
}

func TestDisplayDropsAClickNobodyReads(t *testing.T) {
	d, _ := fakeDisplay(t)
	require.NoError(t, d.Show("q", ask, 0))
	for range cap(d.clicks) + 5 {
		d.press("q", image.Pt(0, 0))
	}
	assert.Len(t, d.clicks, cap(d.clicks), "the display does not block on a full queue")
}

func TestDisplayTimesACardOutUnlessThePointerIsOnIt(t *testing.T) {
	d, _ := fakeDisplay(t)
	require.NoError(t, d.Show("gone", Content{Accent: accent, Title: "saved"}, 20*time.Millisecond))
	require.Eventually(t, func() bool { return !d.Has("gone") }, 5*time.Second, 5*time.Millisecond)

	require.NoError(t, d.Show("held", Content{Accent: accent, Title: "saved"}, 20*time.Millisecond))
	w := d.idOf("held")
	d.handle(input{win: w, kind: inMove, at: image.Pt(5, 5)})
	time.Sleep(150 * time.Millisecond)
	assert.True(t, d.Has("held"), "the pointer holds the card up")
	d.handle(input{win: w, kind: inLeave})
	require.Eventually(t, func() bool { return !d.Has("held") }, HoverHold+5*time.Second, 10*time.Millisecond)

	require.NoError(t, d.Show("kept", Content{Accent: accent, Title: "saved"}, 20*time.Millisecond))
	require.NoError(t, d.Show("kept", Content{Accent: accent, Title: "saved"}, 0))
	time.Sleep(100 * time.Millisecond)
	assert.True(t, d.Has("kept"), "a second Show with no time cancels the first one's time")
	d.expire("nobody")
}

func TestDisplayKeepsACardWithNoRoomUnmapped(t *testing.T) {
	d, f := fakeDisplay(t)
	n := screen.Dy()/Layout(ask, d.fonts).Size.Y + 2
	ids := make([]string, n)
	for i := range ids {
		ids[i] = string(rune('a' + i))
		require.NoError(t, d.Show(ids[i], ask, 0))
	}
	last := func() fakeWin { return f.win(d.idOf(ids[n-1])) }
	assert.False(t, last().shown, "a card that does not fit is not shown over the edge")
	assert.Zero(t, last().paints)
	gone := 0
	for ; gone < n-1 && !last().shown; gone++ {
		d.Hide(ids[gone])
	}
	assert.True(t, last().shown, "it shows when the cards above it go")
	assert.Less(t, gone, n-1)
	assert.LessOrEqual(t, last().rect.Max.Y, screen.Max.Y)

	// A card that grew past the edge goes back to waiting.
	tall := ask
	tall.Body = "line\nline\nline"
	for _, id := range ids[gone:] {
		require.NoError(t, d.Show(id, tall, 0))
	}
	assert.False(t, last().shown)
}

func TestDisplayReportsAWindowItCannotMake(t *testing.T) {
	d, f := fakeDisplay(t)
	f.failNew = errors.New("no more windows")
	require.ErrorContains(t, d.Show("q", ask, 0), "create the card window: no more windows")
	assert.False(t, d.Has("q"))
}

func TestPixelsFollowTheByteOrderOfTheServer(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 1, accent)
	row := pixels(img, 1, 1, true, nil)
	assert.Equal(t, []byte{accent.B, accent.G, accent.R, 0, 0, 0, 0, 0}, row)
	row = pixels(img, 1, 1, false, row)
	assert.Equal(t, []byte{0, accent.R, accent.G, accent.B, 0, 0, 0, 0}, row)
	assert.Len(t, pixels(img, 0, 2, true, nil), 16)
}

func TestScaleFrom(t *testing.T) {
	assert.InDelta(t, 2.0, scaleFrom("2", "Xft.dpi:\t96\n"), 0, "what a person set wins")
	assert.InDelta(t, 2.0, scaleFrom("", "Xcursor.size:\t24\nXft.dpi:\t192\n"), 0)
	assert.InDelta(t, 1.25, scaleFrom("", "Xft.dpi: 120"), 0)
	assert.InDelta(t, 1.0, scaleFrom("", ""), 0)
	assert.InDelta(t, 1.0, scaleFrom("huge", "Xft.dpi: none"), 0)
	assert.InDelta(t, 1.0, scaleFrom("99", "no colon here"), 0, "a scale out of range is not used")
}

func TestFreeArea(t *testing.T) {
	monitor := image.Rect(0, 0, 1920, 1080)
	area := make([]byte, 16)
	for i, v := range []uint32{0, 32, 1920, 1048} {
		xgb.Put32(area[i*4:], v)
	}
	assert.Equal(t, image.Rect(0, 32, 1920, 1080), freeArea(monitor, area), "a top panel moves the cards down")
	assert.Equal(t, monitor, freeArea(monitor, nil))
	second := image.Rect(1920, 0, 3840, 1080)
	assert.Equal(t, second, freeArea(second, area), "a work area that misses the monitor is not used")
}

func TestTranslateXEvents(t *testing.T) {
	in, ok := translate(xproto.ButtonPressEvent{Event: 7, EventX: 3, EventY: 4, Detail: 1})
	assert.True(t, ok)
	assert.Equal(t, input{win: 7, kind: inPress, at: image.Pt(3, 4)}, in)
	_, ok = translate(xproto.ButtonPressEvent{Event: 7, Detail: 3})
	assert.False(t, ok, "only the left button clicks")
	in, ok = translate(xproto.ButtonReleaseEvent{Event: 7, EventX: 3, EventY: 4, Detail: 1})
	assert.True(t, ok)
	assert.Equal(t, inRelease, in.kind)
	in, _ = translate(xproto.MotionNotifyEvent{Event: 7, EventX: 1, EventY: 2})
	assert.Equal(t, input{win: 7, kind: inMove, at: image.Pt(1, 2)}, in)
	in, _ = translate(xproto.EnterNotifyEvent{Event: 7, EventX: 1, EventY: 2})
	assert.Equal(t, inMove, in.kind)
	in, _ = translate(xproto.LeaveNotifyEvent{Event: 7})
	assert.Equal(t, input{win: 7, kind: inLeave}, in)
	in, ok = translate(xproto.ExposeEvent{Window: 7})
	assert.True(t, ok)
	assert.Equal(t, input{win: 7, kind: inExpose}, in)
	_, ok = translate(xproto.ExposeEvent{Window: 7, Count: 2})
	assert.False(t, ok, "only the last of a run of exposes paints")
	_, ok = translate(xproto.KeyPressEvent{})
	assert.False(t, ok)
}

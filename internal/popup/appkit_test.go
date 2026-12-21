package popup

import (
	"image"
	"math"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/objc"
	"github.com/wow-look-at-my/beacon/internal/objc/objctest"
)

// appKitChildEnv marks the child process of the AppKit tests.
const appKitChildEnv = "BEACON_APPKIT_CARD_CHILD"

// macRig is a Display on AppKit: the real one on a macOS host, the in-memory
// one elsewhere. The test plays the person through at and ctrl.
type macRig struct {
	t *testing.T
	d *Display
	a *appkit
}

// childFirst runs the calling test in a child process first on a Mac, so a
// fault inside AppKit fails the test with a crash report. The test then runs
// in this process too, where its coverage counts.
func childFirst(t *testing.T) {
	if fakeHost != nil {
		return
	}
	if os.Getenv(appKitChildEnv) != "" {
		require.NoError(t, objctest.ReportAborts())
		return
	}
	objctest.Child(t, t.Name(), appKitChildEnv, "1")
	if t.Failed() {
		t.FailNow()
	}
}

func newMacRig(t *testing.T) *macRig {
	t.Setenv("BEACON_SCALE", "1")
	d, err := openAppKit()
	require.NoError(t, err)
	r := &macRig{t: t, d: d, a: d.b.(*appkit)}
	r.point(-10, -10, false)
	t.Cleanup(func() { d.Close() })
	return r
}

// point puts the pointer at a pixel of the screen, as the Display counts them.
func (r *macRig) point(x, y int, ctrl bool) {
	r.a.mu.Lock()
	px, py := float64(x)/r.a.perPoint, r.a.screenH-float64(y)/r.a.perPoint
	r.a.mu.Unlock()
	var flags uintptr
	if ctrl {
		flags = objc.ModifierControl
	}
	if fakeHost != nil {
		fakeHost.SetPointer(px, py, ctrl)
		return
	}
	r.a.mu.Lock()
	r.a.probe = func() (float64, float64, uintptr) { return px, py, flags }
	r.a.mu.Unlock()
}

func (r *macRig) win(id string) *macWin {
	r.d.mu.Lock()
	w := r.d.cards[id]
	r.d.mu.Unlock()
	require.NotNil(r.t, w, "no card for %s", id)
	return r.a.win(w.win)
}

// frame asks AppKit where the panel of a card is, in points.
func (r *macRig) frame(id string) [4]float64 {
	_, f := objc.MainSend(r.win(id).panel, "frame", nil)
	return f
}

func (r *macRig) flag(id, sel string) bool {
	v, _ := objc.MainSend(r.win(id).panel, sel, nil)
	return v&0xff != 0
}

func (r *macRig) isOpen(id string) bool {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	w := r.d.cards[id]
	return w != nil && w.open
}

func (r *macRig) open(id string) {
	r.d.mu.Lock()
	at := r.d.cards[id].rect.Min.Add(image.Pt(3, 3))
	r.d.mu.Unlock()
	r.point(at.X, at.Y, true)
	require.Eventually(r.t, func() bool { return r.isOpen(id) }, 5*time.Second, 10*time.Millisecond, "the card of %s did not open", id)
}

// The event types of AppKit for the left and the right button.
const (
	nsLeftMouseDown  = 1
	nsLeftMouseUp    = 2
	nsRightMouseDown = 3
	nsRightMouseUp   = 4
)

// mouse sends one mouse method to the view of a card, with a real NSEvent at
// a pixel of the card. AppKit sends the same message for a click.
func (r *macRig) mouse(id, sel string, kind uintptr, at image.Point) {
	r.mouseWith(id, sel, kind, 0, at)
}

// mouseWith is mouse with the modifier keys that are down.
func (r *macRig) mouseWith(id, sel string, kind, flags uintptr, at image.Point) {
	win := r.win(id)
	r.d.mu.Lock()
	high := r.d.cards[id].rect.Dy()
	r.d.mu.Unlock()
	s := r.a.perPoint
	// The pressure is a float, so it travels in the low half of its register.
	pressure := math.Float64frombits(uint64(math.Float32bits(1)))
	objc.Pool(func() {
		number, _ := objc.MainSend(win.panel, "windowNumber", nil)
		ev := objc.SendFloat(objc.Class("NSEvent"), "mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
			[]float64{(float64(at.X) + 0.5) / s, (float64(high-at.Y) - 0.5) / s, 0, pressure}, kind, flags, number, 0, 0, 1)
		require.NotZero(r.t, ev, "AppKit made no mouse event")
		objc.MainSend(win.view, sel, nil, ev)
	})
}

func (r *macRig) click(id string, at image.Point, down, up string) {
	r.mouse(id, down, nsLeftMouseDown, at)
	r.mouse(id, up, nsLeftMouseUp, at)
}

func (r *macRig) next() Click {
	select {
	case c := <-r.d.Clicks():
		return c
	case <-time.After(10 * time.Second):
		r.t.Fatal("no click came from the card")
		return Click{}
	}
}

func (r *macRig) hit(id string, i int) image.Point {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	h := r.d.cards[id].card.Hits[i].Rect
	return h.Min.Add(h.Size().Div(2))
}

// TestAppKitCardIsAnExactPanelInTheTopRightCorner shows one card through
// AppKit and asks AppKit what it holds.
func TestAppKitCardIsAnExactPanelInTheTopRightCorner(t *testing.T) {
	childFirst(t)
	r := newMacRig(t)
	require.NoError(t, r.d.Show("q", question, 0))
	card := Layout(question, r.d.fonts, false)
	s := r.a.perPoint
	t.Logf("%v pixels in a point, scale %v, area %v", s, r.d.Scale(), r.d.area)
	assert.InDelta(t, s, r.d.Scale(), 0, "one unit of the card is one point")

	var free [4]float64
	objc.Pool(func() {
		screen, _ := objc.MainSend(objc.Send(objc.Class("NSScreen"), "screens"), "objectAtIndex:", nil, 0)
		_, free = objc.MainSend(screen, "visibleFrame", nil)
	})
	fr := r.frame("q")
	assert.InDelta(t, cardWidth, fr[2], 0.01, "the panel is as wide as the card and no wider")
	assert.InDelta(t, float64(card.Size.Y)/s, fr[3], 0.01, "the panel is as high as the closed card")
	assert.InDelta(t, free[0]+free[2]-edgeMargin, fr[0]+fr[2], 0.01, "the card is at the right edge of the free part of the screen")
	assert.InDelta(t, free[1]+free[3]-edgeMargin, fr[1]+fr[3], 0.01, "the card is under the menu bar")

	assert.True(t, r.flag("q", "isVisible"), "the panel is on the screen")
	assert.True(t, r.flag("q", "ignoresMouseEvents"), "a click goes through a closed card")
	assert.False(t, r.flag("q", "isOpaque"), "the screen shows through the faint back")
	assert.False(t, r.flag("q", "hasShadow"), "the panel has no shadow margin")
	assert.False(t, r.flag("q", "hidesOnDeactivate"), "the panel stays while another application is active")
	mask, _ := objc.MainSend(r.win("q").panel, "styleMask", nil)
	assert.Equal(t, uintptr(nsNonactivatingPanel), mask, "the panel has no frame, and a click does not activate beacon")
	picture, _ := objc.MainSend(r.win("q").view, "image", nil)
	require.NotZero(t, picture, "the card is painted")

	if fakeHost != nil {
		r.d.mu.Lock()
		want := r.d.cards["q"].card.Draw(-1, true, 0)
		r.d.mu.Unlock()
		wide, pix := fakeHost.Image(objc.Send(picture, "cgImage"))
		assert.Equal(t, card.Size.X, wide)
		assert.Equal(t, want.Pix, pix, "AppKit holds the pixels that the card draws, row by row")
		assert.Equal(t, uint8(restAlpha), want.RGBAAt(3, card.Size.Y-3).A, "the back of a closed card is faint")
	}

	x, y, _ := readMouse()
	t.Logf("the pointer is at %v, %v", x, y)
	assert.False(t, math.IsNaN(x) || math.IsNaN(y), "AppKit reports the pointer")
}

func TestAppKitCardOpensUnderCtrlAndTakesClicks(t *testing.T) {
	childFirst(t)
	r := newMacRig(t)
	require.NoError(t, r.d.Show("q", question, 0))
	closed := r.frame("q")
	r.open("q")
	full := Layout(question, r.d.fonts, true)
	require.Eventually(t, func() bool { return !r.flag("q", "ignoresMouseEvents") }, 5*time.Second, 10*time.Millisecond, "an open card takes the pointer")
	fr := r.frame("q")
	assert.InDelta(t, float64(full.Size.Y)/r.a.perPoint, fr[3], 0.01, "the open card shows its body and its buttons")
	assert.InDelta(t, closed[1]+closed[3], fr[1]+fr[3], 0.01, "the card grows down from where it was")

	// The first hit is the cross. Then come Allow and Deny.
	r.click("q", r.hit("q", 1), "mouseDown:", "mouseUp:")
	assert.Equal(t, Click{ID: "q", Action: "choice:Allow"}, r.next())
	r.mouseWith("q", "rightMouseDown:", nsRightMouseDown, 0, r.hit("q", 2))
	r.mouseWith("q", "rightMouseUp:", nsRightMouseUp, 0, r.hit("q", 2))
	select {
	case c := <-r.d.Clicks():
		t.Fatalf("a right click, or a click with two fingers, made a click: %+v", c)
	case <-time.After(300 * time.Millisecond):
	}
	r.mouseWith("q", "mouseDown:", nsLeftMouseDown, objc.ModifierControl, r.hit("q", 2))
	r.mouseWith("q", "mouseUp:", nsLeftMouseUp, objc.ModifierControl, r.hit("q", 2))
	assert.Equal(t, Click{ID: "q", Action: "choice:Deny"}, r.next(), "Ctrl with a left click is a click, as on X11")
	r.click("q", image.Pt(3, full.Size.Y-3), "mouseDown:", "mouseUp:")
	assert.Equal(t, Click{ID: "q"}, r.next(), "a click beside the buttons is a click on the card")

	r.mouse("q", "mouseDown:", nsLeftMouseDown, r.hit("q", 1))
	r.mouse("q", "mouseUp:", nsLeftMouseUp, r.hit("q", 2))
	r.click("q", r.hit("q", 0), "mouseDown:", "mouseUp:")
	assert.Equal(t, Click{ID: "q", Action: ActionClose}, r.next(), "a press on one button and a release on another is no click")

	r.point(-10, -10, false)
	require.Eventually(t, func() bool { return !r.isOpen("q") }, 5*time.Second, 10*time.Millisecond, "the card closes when the pointer leaves")
	require.Eventually(t, func() bool { return r.flag("q", "ignoresMouseEvents") }, 5*time.Second, 10*time.Millisecond)
	assert.InDelta(t, closed[3], r.frame("q")[3], 0.01)

	panel := r.win("q").panel
	objc.Send(panel, "retain")
	defer objc.Release(panel)
	r.d.Hide("q")
	visible, _ := objc.MainSend(panel, "isVisible", nil)
	assert.Zero(t, visible&0xff, "a card that goes takes its panel off the screen")

	require.NoError(t, r.d.Close())
	select {
	case _, open := <-r.d.Clicks():
		assert.False(t, open, "the clicks end with the display")
	case <-time.After(10 * time.Second):
		t.Fatal("the clicks did not end")
	}
}

// TestAppKitCardsStackAndWaitForRoom covers a card that shows late: it gets
// its picture when the card above it goes.
func TestAppKitCardsStackAndWaitForRoom(t *testing.T) {
	if fakeHost == nil {
		t.Skip("the in-memory host has a screen that this test can make small")
	}
	frame := [4]float64{0, 0, 1440, 900}
	fakeHost.SetScreen(frame, [4]float64{0, 800, 1440, 60}, 2)
	defer fakeHost.SetScreen(frame, [4]float64{0, 70, 1440, 805}, 2)
	r := newMacRig(t)
	require.NoError(t, r.d.Show("a", Content{Accent: accent, Title: "first"}, 0))
	require.NoError(t, r.d.Show("b", Content{Accent: accent, Title: "second"}, 0))
	assert.True(t, r.flag("a", "isVisible"))
	assert.False(t, r.flag("b", "isVisible"), "a card with no room stays off the screen")
	picture, _ := objc.MainSend(r.win("b").view, "image", nil)
	assert.Zero(t, picture)

	r.d.Hide("a")
	require.Eventually(t, func() bool {
		picture, _ := objc.MainSend(r.win("b").view, "image", nil)
		return picture != 0 && r.flag("b", "isVisible")
	}, 5*time.Second, 10*time.Millisecond, "the card shows with its picture when there is room")
}

func TestAppKitCardsFollowTheScreen(t *testing.T) {
	if fakeHost == nil {
		t.Skip("a test cannot change the screen of a Mac; the in-memory host covers it")
	}
	r := newMacRig(t)
	require.NoError(t, r.d.Show("q", question, 0))
	before := r.frame("q")
	fakeHost.SetScreen([4]float64{0, 0, 1920, 1080}, [4]float64{0, 0, 1920, 1055}, 2)
	defer fakeHost.SetScreen([4]float64{0, 0, 1440, 900}, [4]float64{0, 70, 1440, 805}, 2)
	r.a.mu.Lock()
	r.a.looked = time.Time{}
	r.a.mu.Unlock()
	require.Eventually(t, func() bool { return r.frame("q") != before }, 5*time.Second, 10*time.Millisecond, "the card moves when the screen changes")
	fr := r.frame("q")
	assert.InDelta(t, 1920-edgeMargin, fr[0]+fr[2], 0.01)
	assert.InDelta(t, 1055-edgeMargin, fr[1]+fr[3], 0.01)
	assert.InDelta(t, before[2], fr[2], 0.01, "the card keeps its size")
}

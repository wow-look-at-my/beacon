// appkit.go is the backend on macOS: one borderless panel per card, made
// through the Objective-C bridge. The cards are the same pixels as on X11.

package popup

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"
	"os"
	"sync"
	"time"

	"github.com/wow-look-at-my/beacon/internal/objc"
)

// AppKit constants.
const (
	// A panel with this style takes a click and does not make beacon the active application.
	nsNonactivatingPanel = 1 << 7
	nsBackingBuffered    = 2
	// The level of the status windows: over every window of an application.
	nsStatusWindowLevel = 25
	// On every Space, still while the Spaces change, not in the window cycle, and over a full screen application.
	nsCardBehavior     = 1<<0 | 1<<4 | 1<<6 | 1<<8
	nsAnimationNone    = 2
	nsScaleToFit       = 1
	nsTrackEnterExit   = 0x01
	nsTrackMoves       = 0x02
	nsTrackAlways      = 0x80
	nsTrackVisibleRect = 0x200
	// The pixel format of image.RGBA: the alpha last, the colors already multiplied by it.
	cgPremultipliedLast = 1
)

// screenEvery is how long the display waits between looks at the screen.
const screenEvery = 2 * time.Second

// cgSymbols are the CoreGraphics functions that paint calls.
var cgSymbols = []string{
	"CGColorSpaceCreateWithName", "CGBitmapContextCreate", "CGBitmapContextGetData",
	"CGBitmapContextGetBytesPerRow", "CGBitmapContextCreateImage", "CGContextRelease", "CGImageRelease",
}

// macWin is one card window.
type macWin struct {
	panel, view objc.ID
	rect        image.Rectangle
	shown       bool
}

// appkit is the backend on macOS. The Display counts in pixels from the top
// left corner. AppKit counts in points from the bottom left corner.
type appkit struct {
	d     *Display
	class objc.ID
	space uintptr

	mu     sync.Mutex
	wins   map[winID]*macWin
	byView map[objc.ID]winID
	next   winID
	// perPoint is the pixels in one point. It stays as it was at the start.
	perPoint float64
	// screenH is the height of the first screen in points.
	screenH float64
	looked  time.Time
	// probe reads the pointer. A test on a Mac cannot move the real one.
	probe func() (x, y float64, flags uintptr)

	inputs   chan input
	done     chan struct{}
	doneOnce sync.Once
}

var (
	// cardOwners gives the backend of each card view.
	cardOwners sync.Map
	routeOnce  sync.Once
)

// route passes each mouse event to the backend that owns the view.
func route(events <-chan objc.CardEvent) {
	for ev := range events {
		if a, ok := cardOwners.Load(ev.View); ok {
			a.(*appkit).mouse(ev)
		}
	}
}

func onMain(obj objc.ID, sel string, args ...uintptr) uintptr {
	r, _ := objc.MainSend(obj, sel, nil, args...)
	return r
}

// cg calls a CoreGraphics function. openAppKit made sure that each exists.
func cg(name string, args ...uintptr) uintptr {
	r, err := objc.CCall(name, args...)
	if err != nil {
		slog.Error("a CoreGraphics call failed; a card is not painted", "err", err)
	}
	return r
}

func openAppKit() (*Display, error) {
	if !objc.Available() {
		return nil, errors.New("beacon draws its own cards on a Mac with Apple Silicon only")
	}
	if err := objc.MainReady(); err != nil {
		return nil, err
	}
	class, events, err := objc.CardViewClass()
	if err != nil {
		return nil, err
	}
	for _, name := range cgSymbols {
		if err := objc.Has(name); err != nil {
			return nil, err
		}
	}
	srgb, err := objc.Global("kCGColorSpaceSRGB")
	if err != nil {
		return nil, err
	}
	a := &appkit{
		class: class, wins: map[winID]*macWin{}, byView: map[objc.ID]winID{},
		inputs: make(chan input, 256), done: make(chan struct{}), looked: time.Now(), probe: readMouse,
	}
	if a.space = cg("CGColorSpaceCreateWithName", srgb); a.space == 0 {
		return nil, errors.New("CoreGraphics has no sRGB color space")
	}
	var area image.Rectangle
	objc.Pool(func() {
		// A window needs the application object.
		onMain(objc.Class("NSApplication"), "sharedApplication")
		area, err = a.readScreen()
	})
	if err != nil {
		return nil, err
	}
	fonts, err := NewFonts(scaleFrom(os.Getenv("BEACON_SCALE"), "") * a.perPoint)
	if err != nil {
		return nil, fmt.Errorf("load the card fonts: %w", err)
	}
	a.d = newDisplay(a, fonts, area)
	routeOnce.Do(func() { go route(events) })
	go a.loop()
	go a.d.follow(a.done, a.watchScreen)
	return a.d, nil
}

// readScreen measures the first screen, which holds the menu bar. It returns
// the part that the menu bar and the Dock leave free, in pixels.
func (a *appkit) readScreen() (image.Rectangle, error) {
	screens := onMain(objc.Class("NSScreen"), "screens")
	if screens == 0 || onMain(screens, "count") == 0 {
		return image.Rectangle{}, errors.New("macOS reports no screen to draw the cards on")
	}
	screen := onMain(screens, "objectAtIndex:", 0)
	_, frame := objc.MainSend(screen, "frame", nil)
	_, free := objc.MainSend(screen, "visibleFrame", nil)
	_, scale := objc.MainSend(screen, "backingScaleFactor", nil)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.perPoint == 0 {
		a.perPoint = max(scale[0], 1)
	}
	a.screenH = frame[3]
	px := func(v float64) int { return int(math.Round(v * a.perPoint)) }
	return image.Rect(px(free[0]), px(a.screenH-free[1]-free[3]), px(free[0]+free[2]), px(a.screenH-free[1])), nil
}

// watchScreen moves the cards when the screen changed: another monitor, or the Dock.
func (a *appkit) watchScreen() {
	a.mu.Lock()
	due := time.Since(a.looked) >= screenEvery
	if due {
		a.looked = time.Now()
	}
	a.mu.Unlock()
	if !due {
		return
	}
	area, err := a.readScreen()
	if err != nil {
		slog.Error("measure the screen for the cards", "err", err)
		return
	}
	a.d.setArea(area)
}

func (a *appkit) end() { a.doneOnce.Do(func() { close(a.done) }) }

// loop passes the inputs to the display until the backend closes.
func (a *appkit) loop() {
	defer close(a.d.clicks)
	for {
		select {
		case <-a.done:
			return
		case in := <-a.inputs:
			a.d.handle(in)
		}
	}
}

// send queues an input. It must not wait: the caller can hold the lock that loop needs.
func (a *appkit) send(in input) {
	select {
	case a.inputs <- in:
	default:
		slog.Error("an input for a card was dropped: the display does not keep up", "kind", in.kind)
	}
}

var mouseKinds = map[int]int{
	objc.CardDown:  inPress,
	objc.CardUp:    inRelease,
	objc.CardMove:  inMove,
	objc.CardLeave: inLeave,
}

// mouse turns an event of a card view into an input.
func (a *appkit) mouse(ev objc.CardEvent) {
	a.mu.Lock()
	id, ok := a.byView[ev.View]
	var high int
	if ok {
		high = a.wins[id].rect.Dy()
	}
	scale := a.perPoint
	a.mu.Unlock()
	if !ok {
		return
	}
	at := image.Pt(int(math.Floor(ev.X*scale)), int(math.Floor(float64(high)-ev.Y*scale)))
	a.send(input{win: id, kind: mouseKinds[ev.Kind], at: at})
}

func (a *appkit) win(w winID) *macWin {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.wins[w]
}

// points turns a rectangle of pixels into an AppKit frame.
func (a *appkit) points(r image.Rectangle) []float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.perPoint
	return []float64{float64(r.Min.X) / s, a.screenH - float64(r.Max.Y)/s, float64(r.Dx()) / s, float64(r.Dy()) / s}
}

func (a *appkit) create(size image.Point, name string) (id winID, err error) {
	objc.Pool(func() { id, err = a.makeWindow(size, name) })
	return id, err
}

func (a *appkit) makeWindow(size image.Point, name string) (winID, error) {
	frame := a.points(image.Rectangle{Max: size})
	frame[0], frame[1] = 0, 0
	panel, _ := objc.MainSend(objc.Send(objc.Class("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:", frame, nsNonactivatingPanel, nsBackingBuffered, 0)
	if panel == 0 {
		return 0, errors.New("AppKit made no panel for the card")
	}
	onMain(panel, "setReleasedWhenClosed:", 0)
	onMain(panel, "setOpaque:", 0)
	onMain(panel, "setBackgroundColor:", objc.Send(objc.Class("NSColor"), "clearColor"))
	onMain(panel, "setHasShadow:", 0)
	onMain(panel, "setLevel:", nsStatusWindowLevel)
	onMain(panel, "setCollectionBehavior:", nsCardBehavior)
	onMain(panel, "setAnimationBehavior:", nsAnimationNone)
	// A panel hides when its application is not the active one. beacon never is.
	onMain(panel, "setHidesOnDeactivate:", 0)
	onMain(panel, "setFloatingPanel:", 1)
	onMain(panel, "setBecomesKeyOnlyIfNeeded:", 1)
	title := objc.String(name)
	onMain(panel, "setTitle:", title)
	objc.Release(title)

	view, _ := objc.MainSend(objc.Send(a.class, "alloc"), "initWithFrame:", frame)
	if view == 0 {
		onMain(panel, "close")
		objc.Release(panel)
		return 0, errors.New("AppKit made no view for the card")
	}
	onMain(view, "setImageScaling:", nsScaleToFit)
	// With this option the area follows the view, and the rectangle is not read.
	area, _ := objc.MainSend(objc.Send(objc.Class("NSTrackingArea"), "alloc"), "initWithRect:options:owner:userInfo:", frame,
		nsTrackEnterExit|nsTrackMoves|nsTrackAlways|nsTrackVisibleRect, view, 0)
	onMain(view, "addTrackingArea:", area)
	objc.Release(area)
	onMain(panel, "setContentView:", view)
	// The panel keeps the view.
	objc.Release(view)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	a.wins[a.next] = &macWin{panel: panel, view: view}
	a.byView[view] = a.next
	cardOwners.Store(view, a)
	return a.next, nil
}

func (a *appkit) place(w winID, r image.Rectangle) {
	win := a.win(w)
	if win == nil {
		return
	}
	a.mu.Lock()
	win.rect = r
	shown := win.shown
	a.mu.Unlock()
	objc.MainSend(win.panel, "setFrame:display:", a.points(r), 1)
	if shown {
		onMain(win.panel, "orderFrontRegardless")
	}
}

func (a *appkit) setShown(w winID, shown bool) {
	win := a.win(w)
	if win == nil {
		return
	}
	a.mu.Lock()
	win.shown = shown
	a.mu.Unlock()
	if !shown {
		onMain(win.panel, "orderOut:", 0)
		return
	}
	// This call shows the panel and leaves the active application as it is.
	onMain(win.panel, "orderFrontRegardless")
	// The display paints a window only while it shows, so a window that shows now needs its picture.
	a.send(input{win: w, kind: inExpose})
}

func (a *appkit) destroy(w winID) {
	a.mu.Lock()
	win := a.wins[w]
	if win != nil {
		delete(a.wins, w)
		delete(a.byView, win.view)
		cardOwners.Delete(win.view)
	}
	a.mu.Unlock()
	if win == nil {
		return
	}
	onMain(win.panel, "orderOut:", 0)
	onMain(win.panel, "close")
	objc.Release(win.panel)
}

// paint copies the picture into a CoreGraphics image and gives it to the view.
func (a *appkit) paint(w winID, img *image.RGBA) {
	win := a.win(w)
	if win == nil {
		return
	}
	wide, high := img.Rect.Dx(), img.Rect.Dy()
	// CoreGraphics owns the pixels of this context, so the image never points at memory of Go.
	ctx := cg("CGBitmapContextCreate", 0, uintptr(wide), uintptr(high), 8, 0, a.space, cgPremultipliedLast)
	if ctx == 0 {
		slog.Error("CoreGraphics made no bitmap for a card; the card keeps its old picture", "width", wide, "height", high)
		return
	}
	stride := int(cg("CGBitmapContextGetBytesPerRow", ctx))
	dst := objc.Bytes(cg("CGBitmapContextGetData", ctx), stride*high)
	for y := range high {
		copy(dst[y*stride:y*stride+wide*4], img.Pix[y*img.Stride:])
	}
	picture := cg("CGBitmapContextCreateImage", ctx)
	cg("CGContextRelease", ctx)
	a.mu.Lock()
	s := a.perPoint
	a.mu.Unlock()
	objc.Pool(func() {
		ns := objc.SendFloat(objc.Send(objc.Class("NSImage"), "alloc"), "initWithCGImage:size:", []float64{float64(wide) / s, float64(high) / s}, picture)
		onMain(win.view, "setImage:", ns)
		objc.Release(ns)
	})
	cg("CGImageRelease", picture)
}

func (a *appkit) setInput(w winID, on bool) {
	win := a.win(w)
	if win == nil {
		return
	}
	ignore := uintptr(1)
	if on {
		ignore = 0
	}
	onMain(win.panel, "setIgnoresMouseEvents:", ignore)
}

// readMouse asks AppKit where the pointer is on the screen, in points, and which modifier keys are down.
func readMouse() (x, y float64, flags uintptr) {
	objc.Pool(func() {
		event := objc.Class("NSEvent")
		_, at := objc.SendRet(event, "mouseLocation", nil)
		x, y = at[0], at[1]
		flags = objc.Send(event, "modifierFlags")
	})
	return x, y, flags
}

func (a *appkit) pointer() (image.Point, bool, error) {
	a.mu.Lock()
	probe := a.probe
	a.mu.Unlock()
	x, y, flags := probe()
	a.mu.Lock()
	defer a.mu.Unlock()
	p := image.Pt(int(math.Floor(x*a.perPoint)), int(math.Floor((a.screenH-y)*a.perPoint)))
	return p, flags&objc.ModifierControl != 0, nil
}

// seeThrough is always true: the window server of macOS blends every window.
func (a *appkit) seeThrough() bool { return true }

// settle has nothing to wait for: each call returns after AppKit did it.
func (a *appkit) settle() error { return nil }

func (a *appkit) close() {
	a.end()
	a.mu.Lock()
	ids := make([]winID, 0, len(a.wins))
	for id := range a.wins {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.destroy(id)
	}
}

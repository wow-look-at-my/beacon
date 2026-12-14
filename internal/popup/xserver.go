// xserver.go holds xserver.

package popup

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

// xserver is the backend on an X server. A card is one override-redirect
// window: no window manager adds a frame, a shadow margin or focus.
type xserver struct {
	conn   *xgb.Conn
	screen *xproto.ScreenInfo
	gc     xproto.Gcontext
	lsb    bool
	chunk  int

	// The visual of the card windows. With argb set it has an alpha channel.
	depth  byte
	visual xproto.Visualid
	cmap   xproto.Colormap
	argb   bool
	// shaped: the server can take a window out of the pointer's way.
	shaped bool
	// cmAtom is the selection that a compositor owns while it runs.
	cmAtom     xproto.Atom
	composited atomic.Bool

	done     chan struct{}
	doneOnce sync.Once
}

// Open connects to the X server that DISPLAY names.
func Open() (*Display, error) {
	if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("DISPLAY is not set, so there is no X server to draw on")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to the X server: %w", err)
	}
	x, err := newXServer(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	fonts, err := NewFonts(scaleFrom(os.Getenv("BEACON_SCALE"), string(x.rootProp(xproto.AtomResourceManager))))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("load the card fonts: %w", err)
	}
	d := newDisplay(x, fonts, x.workArea())
	go x.loop(d)
	go x.watch(d)
	return d, nil
}

// argbVisual finds a 32-bit visual with the channels where pixels puts them.
func argbVisual(screen *xproto.ScreenInfo) (xproto.Visualid, bool) {
	for _, d := range screen.AllowedDepths {
		if d.Depth != 32 {
			continue
		}
		for _, v := range d.Visuals {
			if v.Class == xproto.VisualClassTrueColor && v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff {
				return v.VisualId, true
			}
		}
	}
	return 0, false
}

func newXServer(conn *xgb.Conn) (*xserver, error) {
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	bpp := 0
	for _, pf := range setup.PixmapFormats {
		if pf.Depth == screen.RootDepth {
			bpp = int(pf.BitsPerPixel)
		}
	}
	if screen.RootDepth != 24 || bpp != 32 {
		return nil, fmt.Errorf("the X screen has depth %d at %d bits per pixel; the cards need depth 24 at 32", screen.RootDepth, bpp)
	}
	x := &xserver{
		conn: conn, screen: screen,
		lsb:   setup.ImageByteOrder == xproto.ImageOrderLSBFirst,
		chunk: int(setup.MaximumRequestLength)*4 - 64,
		depth: screen.RootDepth, visual: screen.RootVisual, cmap: screen.DefaultColormap,
		done: make(chan struct{}),
	}
	// A graphics context draws only on its own depth. like is a drawable of the depth of the card windows.
	like := xproto.Drawable(screen.Root)
	if visual, ok := argbVisual(screen); ok {
		cmap, err := xproto.NewColormapId(conn)
		if err != nil {
			return nil, err
		}
		if err := xproto.CreateColormapChecked(conn, xproto.ColormapAllocNone, cmap, screen.Root, visual).Check(); err != nil {
			return nil, fmt.Errorf("create the colormap of the cards: %w", err)
		}
		pix, err := xproto.NewPixmapId(conn)
		if err != nil {
			return nil, err
		}
		if err := xproto.CreatePixmapChecked(conn, 32, pix, xproto.Drawable(screen.Root), 1, 1).Check(); err != nil {
			return nil, fmt.Errorf("create a 32-bit pixmap: %w", err)
		}
		x.depth, x.visual, x.cmap, x.argb, like = 32, visual, cmap, true, xproto.Drawable(pix)
	}
	var err error
	if x.gc, err = xproto.NewGcontextId(conn); err != nil {
		return nil, err
	}
	if err := xproto.CreateGCChecked(conn, x.gc, like, 0, nil).Check(); err != nil {
		return nil, fmt.Errorf("create the graphics context: %w", err)
	}
	if x.shaped = shape.Init(conn) == nil; !x.shaped {
		slog.Error("the X server has no Shape extension: a card takes every click on it, open or closed")
	}
	x.cmAtom = x.atom(fmt.Sprintf("_NET_WM_CM_S%d", conn.DefaultScreen))
	if x.checkCompositor(); !x.composited.Load() {
		slog.Warn("the X display has no compositor with an alpha visual: the cards are solid until one runs")
	}
	return x, nil
}

// checkCompositor records whether a compositor runs. Only then does the
// screen show through a faint pixel.
func (x *xserver) checkCompositor() {
	on := false
	if x.argb && x.cmAtom != xproto.AtomNone {
		if r, err := xproto.GetSelectionOwner(x.conn, x.cmAtom).Reply(); err == nil {
			on = r.Owner != xproto.WindowNone
		}
	}
	x.composited.Store(on)
}

func (x *xserver) seeThrough() bool { return x.composited.Load() }

func (x *xserver) pointer() (image.Point, bool, error) {
	r, err := xproto.QueryPointer(x.conn, x.screen.Root).Reply()
	if err != nil {
		return image.Point{}, false, fmt.Errorf("read the pointer: %w", err)
	}
	return image.Pt(int(r.RootX), int(r.RootY)), r.Mask&xproto.ModMaskControl != 0, nil
}

// setInput gives the window its whole area as input region, or none.
func (x *xserver) setInput(w winID, on bool) {
	if !x.shaped {
		return
	}
	if on {
		shape.Mask(x.conn, shape.SoSet, shape.SkInput, xproto.Window(w), 0, 0, xproto.PixmapNone)
		return
	}
	shape.Rectangles(x.conn, shape.SoSet, shape.SkInput, xproto.ClipOrderingUnsorted, xproto.Window(w), 0, 0, nil)
}

// compositorEvery is how long the display waits between looks for a compositor.
const compositorEvery = 2 * time.Second

// watch polls the pointer until the connection ends. The display sets the pace.
func (x *xserver) watch(d *Display) {
	period := pollEvery
	t := time.NewTicker(period)
	defer t.Stop()
	looked := time.Now()
	for {
		select {
		case <-x.done:
			return
		case <-t.C:
		}
		if time.Since(looked) >= compositorEvery {
			x.checkCompositor()
			looked = time.Now()
		}
		if err := d.poll(); err != nil {
			select {
			case <-x.done:
				return
			default:
				slog.Error("follow the pointer for the cards", "err", err)
			}
		}
		if next := d.pace(); next != period {
			period = next
			t.Reset(period)
		}
	}
}

func (x *xserver) end() { x.doneOnce.Do(func() { close(x.done) }) }

// scaleFrom reads the scale a person set, else the Xft.dpi line of the X
// resources that the desktop publishes.
func scaleFrom(env, resources string) float64 {
	if v, err := strconv.ParseFloat(env, 64); err == nil && v >= 0.5 && v <= 8 {
		return v
	}
	for _, line := range strings.Split(resources, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != "Xft.dpi" {
			continue
		}
		if dpi, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && dpi >= 48 {
			return float64(int(dpi/96*4+0.5)) / 4
		}
	}
	return 1
}

// freeArea is the part of the monitor that panels leave free. workarea is the
// value of _NET_WORKAREA, or nil.
func freeArea(monitor image.Rectangle, workarea []byte) image.Rectangle {
	if len(workarea) < 16 {
		return monitor
	}
	u := func(i int) int { return int(xgb.Get32(workarea[i*4:])) }
	if free := image.Rect(u(0), u(1), u(0)+u(2), u(1)+u(3)).Intersect(monitor); !free.Empty() {
		return free
	}
	return monitor
}

func (x *xserver) atom(name string) xproto.Atom {
	r, err := xproto.InternAtom(x.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return xproto.AtomNone
	}
	return r.Atom
}

func (x *xserver) rootProp(prop xproto.Atom) []byte {
	if prop == xproto.AtomNone {
		return nil
	}
	r, err := xproto.GetProperty(x.conn, false, x.screen.Root, prop, xproto.GetPropertyTypeAny, 0, 1<<16).Reply()
	if err != nil {
		return nil
	}
	return r.Value
}

func (x *xserver) workArea() image.Rectangle {
	monitor := image.Rect(0, 0, int(x.screen.WidthInPixels), int(x.screen.HeightInPixels))
	if mon, ok := x.primary(); ok {
		monitor = mon
	}
	return freeArea(monitor, x.rootProp(x.atom("_NET_WORKAREA")))
}

func (x *xserver) primary() (image.Rectangle, bool) {
	if randr.Init(x.conn) != nil {
		return image.Rectangle{}, false
	}
	p, err := randr.GetOutputPrimary(x.conn, x.screen.Root).Reply()
	if err != nil || p.Output == 0 {
		return image.Rectangle{}, false
	}
	out, err := randr.GetOutputInfo(x.conn, p.Output, 0).Reply()
	if err != nil || out.Crtc == 0 {
		return image.Rectangle{}, false
	}
	c, err := randr.GetCrtcInfo(x.conn, out.Crtc, 0).Reply()
	if err != nil || c.Width == 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(c.X), int(c.Y), int(c.X)+int(c.Width), int(c.Y)+int(c.Height)), true
}

func (x *xserver) create(size image.Point, name string) (winID, error) {
	win, err := xproto.NewWindowId(x.conn)
	if err != nil {
		return 0, err
	}
	// A window of another depth than its parent needs its own border pixel and colormap.
	mask := uint32(xproto.CwBackPixel | xproto.CwBorderPixel | xproto.CwOverrideRedirect | xproto.CwEventMask | xproto.CwColormap)
	back := uint32(0x1f2024)
	if x.argb {
		back = 0
	}
	values := []uint32{
		back,
		0,
		1,
		xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease |
			xproto.EventMaskPointerMotion | xproto.EventMaskEnterWindow | xproto.EventMaskLeaveWindow,
		uint32(x.cmap),
	}
	err = xproto.CreateWindowChecked(x.conn, x.depth, win, x.screen.Root,
		0, 0, uint16(size.X), uint16(size.Y), 0,
		xproto.WindowClassInputOutput, x.visual, mask, values).Check()
	if err != nil {
		return 0, err
	}
	if kind, note := x.atom("_NET_WM_WINDOW_TYPE"), x.atom("_NET_WM_WINDOW_TYPE_NOTIFICATION"); kind != xproto.AtomNone && note != xproto.AtomNone {
		data := make([]byte, 4)
		xgb.Put32(data, uint32(note))
		xproto.ChangeProperty(x.conn, xproto.PropModeReplace, win, kind, xproto.AtomAtom, 32, 1, data)
	}
	xproto.ChangeProperty(x.conn, xproto.PropModeReplace, win, xproto.AtomWmName, xproto.AtomString, 8, uint32(len(name)), []byte(name))
	return winID(win), nil
}

func (x *xserver) place(w winID, r image.Rectangle) {
	xproto.ConfigureWindow(x.conn, xproto.Window(w),
		xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight|xproto.ConfigWindowStackMode,
		[]uint32{uint32(r.Min.X), uint32(r.Min.Y), uint32(r.Dx()), uint32(r.Dy()), xproto.StackModeAbove})
}

func (x *xserver) setShown(w winID, shown bool) {
	if shown {
		xproto.MapWindow(x.conn, xproto.Window(w))
		return
	}
	xproto.UnmapWindow(x.conn, xproto.Window(w))
}

func (x *xserver) destroy(w winID) { xproto.DestroyWindow(x.conn, xproto.Window(w)) }

// paint sends the image in strips that fit one request.
func (x *xserver) paint(w winID, img *image.RGBA) {
	width, height := img.Rect.Dx(), img.Rect.Dy()
	rows := max(x.chunk/(width*4), 1)
	var buf []byte
	for top := 0; top < height; top += rows {
		n := min(rows, height-top)
		buf = pixels(img, top, n, x.lsb, buf)
		xproto.PutImage(x.conn, xproto.ImageFormatZPixmap, xproto.Drawable(w), x.gc,
			uint16(width), uint16(n), 0, int16(top), 0, x.depth, buf)
	}
}

func (x *xserver) settle() error {
	if _, err := xproto.GetInputFocus(x.conn).Reply(); err != nil {
		return fmt.Errorf("the X server did not answer: %w", err)
	}
	return nil
}

func (x *xserver) close() {
	x.end()
	x.conn.Close()
}

// loop passes the events of the X server to the display until the
// connection ends.
func (x *xserver) loop(d *Display) {
	defer close(d.clicks)
	defer x.end()
	for {
		ev, err := x.conn.WaitForEvent()
		if ev == nil && err == nil {
			slog.Error("the X server connection ended; the cards are gone")
			return
		}
		if err != nil {
			slog.Error("X server error", "err", err)
			continue
		}
		if in, ok := translate(ev); ok {
			d.handle(in)
		}
	}
}

// translate turns an X event into an input. It reports false for an event
// the cards do not use.
func translate(ev xgb.Event) (input, bool) {
	at := func(x, y int16) image.Point { return image.Pt(int(x), int(y)) }
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		return input{win: winID(e.Window), kind: inExpose}, e.Count == 0
	case xproto.MotionNotifyEvent:
		return input{win: winID(e.Event), kind: inMove, at: at(e.EventX, e.EventY)}, true
	case xproto.EnterNotifyEvent:
		return input{win: winID(e.Event), kind: inMove, at: at(e.EventX, e.EventY)}, true
	case xproto.LeaveNotifyEvent:
		return input{win: winID(e.Event), kind: inLeave}, true
	case xproto.ButtonPressEvent:
		return input{win: winID(e.Event), kind: inPress, at: at(e.EventX, e.EventY)}, e.Detail == 1
	case xproto.ButtonReleaseEvent:
		return input{win: winID(e.Event), kind: inRelease, at: at(e.EventX, e.EventY)}, e.Detail == 1
	}
	return input{}, false
}

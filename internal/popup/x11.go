// x11.go holds edgeMargin.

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
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
)

// Screen margins at one scale, in pixels.
const (
	edgeMargin = 8
	stackGap   = 6
)

// noPress marks a window with no button held on it.
const noPress = -2

// HoverHold is how long a card stays past its time while the pointer is on it.
const HoverHold = 2 * time.Second

// Click is one click on a card. An empty Action is a click on the card itself.
type Click struct {
	ID     string
	Action string
}

type window struct {
	id      string
	win     xproto.Window
	card    *Card
	hover   int
	pressed int
	inside  bool
	size    image.Point
	mapped  bool
	timer   *time.Timer
}

// Display is a connection to one X server and the cards it shows there.
type Display struct {
	conn   *xgb.Conn
	screen *xproto.ScreenInfo
	gc     xproto.Gcontext
	fonts  *Fonts
	area   image.Rectangle
	lsb    bool
	chunk  int
	clicks chan Click

	mu    sync.Mutex
	cards map[string]*window
	byWin map[xproto.Window]*window
	order []string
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
	d, err := newDisplay(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	go d.loop()
	return d, nil
}

func newDisplay(conn *xgb.Conn) (*Display, error) {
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
	d := &Display{
		conn: conn, screen: screen,
		lsb:    setup.ImageByteOrder == xproto.ImageOrderLSBFirst,
		chunk:  int(setup.MaximumRequestLength)*4 - 64,
		clicks: make(chan Click, 32),
		cards:  map[string]*window{},
		byWin:  map[xproto.Window]*window{},
	}
	scale := d.scale()
	var err error
	if d.fonts, err = NewFonts(scale); err != nil {
		return nil, fmt.Errorf("load the card fonts: %w", err)
	}
	d.area = d.workArea()
	if d.gc, err = xproto.NewGcontextId(conn); err != nil {
		return nil, err
	}
	if err := xproto.CreateGCChecked(conn, d.gc, xproto.Drawable(screen.Root), 0, nil).Check(); err != nil {
		return nil, fmt.Errorf("create the graphics context: %w", err)
	}
	return d, nil
}

// Clicks delivers the clicks. The channel closes when the X server goes away.
func (d *Display) Clicks() <-chan Click { return d.clicks }

// Scale is the factor every card size is drawn at.
func (d *Display) Scale() float64 { return d.fonts.scale }

// Close ends the connection. Every card goes with it.
func (d *Display) Close() error {
	d.conn.Close()
	return nil
}

func (d *Display) atom(name string) xproto.Atom {
	r, err := xproto.InternAtom(d.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return xproto.AtomNone
	}
	return r.Atom
}

func (d *Display) rootProp(prop xproto.Atom) []byte {
	if prop == xproto.AtomNone {
		return nil
	}
	r, err := xproto.GetProperty(d.conn, false, d.screen.Root, prop, xproto.GetPropertyTypeAny, 0, 1<<16).Reply()
	if err != nil {
		return nil
	}
	return r.Value
}

// scale reads BEACON_SCALE, else the Xft.dpi the desktop publishes.
func (d *Display) scale() float64 {
	if v, err := strconv.ParseFloat(os.Getenv("BEACON_SCALE"), 64); err == nil && v >= 0.5 && v <= 8 {
		return v
	}
	for _, line := range strings.Split(string(d.rootProp(xproto.AtomResourceManager)), "\n") {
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

// workArea is the part of the primary monitor that panels leave free.
func (d *Display) workArea() image.Rectangle {
	area := image.Rect(0, 0, int(d.screen.WidthInPixels), int(d.screen.HeightInPixels))
	if mon, ok := d.primary(); ok {
		area = mon
	}
	v := d.rootProp(d.atom("_NET_WORKAREA"))
	if len(v) < 16 {
		return area
	}
	u := func(i int) int { return int(xgb.Get32(v[i*4:])) }
	if free := image.Rect(u(0), u(1), u(0)+u(2), u(1)+u(3)).Intersect(area); !free.Empty() {
		area = free
	}
	return area
}

func (d *Display) primary() (image.Rectangle, bool) {
	if randr.Init(d.conn) != nil {
		return image.Rectangle{}, false
	}
	p, err := randr.GetOutputPrimary(d.conn, d.screen.Root).Reply()
	if err != nil || p.Output == 0 {
		return image.Rectangle{}, false
	}
	out, err := randr.GetOutputInfo(d.conn, p.Output, 0).Reply()
	if err != nil || out.Crtc == 0 {
		return image.Rectangle{}, false
	}
	c, err := randr.GetCrtcInfo(d.conn, out.Crtc, 0).Reply()
	if err != nil || c.Width == 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(c.X), int(c.Y), int(c.X)+int(c.Width), int(c.Y)+int(c.Height)), true
}

// Show puts up the card for id, or replaces the one it has. A ttl over zero
// takes the card down after that long.
func (d *Display) Show(id string, c Content, ttl time.Duration) error {
	card := Layout(c, d.fonts)
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.cards[id]
	if !ok {
		var err error
		if w, err = d.create(id, card.Size); err != nil {
			return err
		}
		d.cards[id] = w
		d.byWin[w.win] = w
		d.order = append(d.order, id)
	}
	w.card = card
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	if ttl > 0 {
		w.timer = time.AfterFunc(ttl, func() { d.expire(id) })
	}
	d.arrange()
	d.paint(w)
	return d.settle()
}

// settle waits until the X server did every request so far. The card is
// then on the screen, and an error of the connection shows here.
func (d *Display) settle() error {
	if _, err := xproto.GetInputFocus(d.conn).Reply(); err != nil {
		return fmt.Errorf("the X server did not answer: %w", err)
	}
	return nil
}

// Has reports whether a card for id is up.
func (d *Display) Has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.cards[id]
	return ok
}

// Hide takes the card for id down. It does nothing when there is none.
func (d *Display) Hide(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hide(id)
}

func (d *Display) hide(id string) {
	w, ok := d.cards[id]
	if !ok {
		return
	}
	if w.timer != nil {
		w.timer.Stop()
	}
	xproto.DestroyWindow(d.conn, w.win)
	delete(d.cards, id)
	delete(d.byWin, w.win)
	for i, o := range d.order {
		if o == id {
			d.order = append(d.order[:i], d.order[i+1:]...)
			break
		}
	}
	d.arrange()
	if err := d.settle(); err != nil {
		slog.Error("take a card down", "card", id, "err", err)
	}
}

// expire takes a card down when its time is over. The pointer holds it up.
func (d *Display) expire(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.cards[id]
	if !ok {
		return
	}
	if w.inside {
		w.timer = time.AfterFunc(HoverHold, func() { d.expire(id) })
		return
	}
	d.hide(id)
}

func (d *Display) create(id string, size image.Point) (*window, error) {
	win, err := xproto.NewWindowId(d.conn)
	if err != nil {
		return nil, err
	}
	// Override-redirect keeps the window manager away: no frame, no shadow margin, no focus.
	mask := uint32(xproto.CwBackPixel | xproto.CwOverrideRedirect | xproto.CwEventMask)
	values := []uint32{
		0x1f2024,
		1,
		xproto.EventMaskExposure | xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease |
			xproto.EventMaskPointerMotion | xproto.EventMaskEnterWindow | xproto.EventMaskLeaveWindow,
	}
	err = xproto.CreateWindowChecked(d.conn, d.screen.RootDepth, win, d.screen.Root,
		0, 0, uint16(size.X), uint16(size.Y), 0,
		xproto.WindowClassInputOutput, d.screen.RootVisual, mask, values).Check()
	if err != nil {
		return nil, fmt.Errorf("create the card window: %w", err)
	}
	if kind, note := d.atom("_NET_WM_WINDOW_TYPE"), d.atom("_NET_WM_WINDOW_TYPE_NOTIFICATION"); kind != xproto.AtomNone && note != xproto.AtomNone {
		data := make([]byte, 4)
		xgb.Put32(data, uint32(note))
		xproto.ChangeProperty(d.conn, xproto.PropModeReplace, win, kind, xproto.AtomAtom, 32, 1, data)
	}
	name := "beacon: " + id
	xproto.ChangeProperty(d.conn, xproto.PropModeReplace, win, xproto.AtomWmName, xproto.AtomString, 8, uint32(len(name)), []byte(name))
	return &window{id: id, win: win, hover: -1, pressed: noPress, size: size}, nil
}

// arrange stacks the cards down from the top right corner. A card with no
// room left stays unmapped until one above it goes.
func (d *Display) arrange() {
	f := d.fonts
	y := d.area.Min.Y + f.px(edgeMargin)
	for _, id := range d.order {
		w := d.cards[id]
		size := w.card.Size
		x := d.area.Max.X - f.px(edgeMargin) - size.X
		if y+size.Y > d.area.Max.Y {
			if w.mapped {
				xproto.UnmapWindow(d.conn, w.win)
				w.mapped = false
			}
			continue
		}
		xproto.ConfigureWindow(d.conn, w.win,
			xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight|xproto.ConfigWindowStackMode,
			[]uint32{uint32(x), uint32(y), uint32(size.X), uint32(size.Y), xproto.StackModeAbove})
		w.size = size
		if !w.mapped {
			xproto.MapWindow(d.conn, w.win)
			w.mapped = true
		}
		y += size.Y + f.px(stackGap)
	}
}

// paint sends the card to its window, in strips that fit one request.
func (d *Display) paint(w *window) {
	if !w.mapped {
		return
	}
	img := w.card.Draw(w.hover)
	width, height := img.Rect.Dx(), img.Rect.Dy()
	rows := max(d.chunk/(width*4), 1)
	buf := make([]byte, 0, rows*width*4)
	for top := 0; top < height; top += rows {
		n := min(rows, height-top)
		buf = buf[:n*width*4]
		for y := range n {
			src := img.Pix[(top+y)*img.Stride : (top+y)*img.Stride+width*4]
			dst := buf[y*width*4:]
			for x := 0; x < width*4; x += 4 {
				if d.lsb {
					dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 0
				} else {
					dst[x], dst[x+1], dst[x+2], dst[x+3] = 0, src[x], src[x+1], src[x+2]
				}
			}
		}
		xproto.PutImage(d.conn, xproto.ImageFormatZPixmap, xproto.Drawable(w.win), d.gc,
			uint16(width), uint16(n), 0, int16(top), 0, d.screen.RootDepth, buf)
	}
}

func (d *Display) loop() {
	defer close(d.clicks)
	for {
		ev, err := d.conn.WaitForEvent()
		if ev == nil && err == nil {
			slog.Error("the X server connection ended; the cards are gone")
			return
		}
		if err != nil {
			slog.Error("X server error", "err", err)
			continue
		}
		d.handle(ev)
	}
}

func (d *Display) handle(ev xgb.Event) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		if w := d.byWin[e.Window]; w != nil && e.Count == 0 {
			d.paint(w)
		}
	case xproto.MotionNotifyEvent:
		d.point(d.byWin[e.Event], image.Pt(int(e.EventX), int(e.EventY)))
	case xproto.EnterNotifyEvent:
		d.point(d.byWin[e.Event], image.Pt(int(e.EventX), int(e.EventY)))
	case xproto.LeaveNotifyEvent:
		if w := d.byWin[e.Event]; w != nil {
			w.pressed = noPress
			d.point(w, image.Pt(-1, -1))
		}
	case xproto.ButtonPressEvent:
		if w := d.byWin[e.Event]; w != nil && e.Detail == 1 {
			w.pressed = w.card.HitAt(image.Pt(int(e.EventX), int(e.EventY)))
		}
	case xproto.ButtonReleaseEvent:
		w := d.byWin[e.Event]
		p := image.Pt(int(e.EventX), int(e.EventY))
		if w == nil || e.Detail != 1 || !p.In(image.Rectangle{Max: w.size}) {
			return
		}
		hit := w.card.HitAt(p)
		if hit != w.pressed {
			w.pressed = noPress
			return
		}
		w.pressed = noPress
		click := Click{ID: w.id}
		if hit >= 0 {
			click.Action = w.card.Hits[hit].Action
		}
		select {
		case d.clicks <- click:
		default:
			slog.Error("a card click was dropped: nothing reads the clicks", "card", w.id)
		}
	}
}

// point records what the pointer is on and repaints when that changed.
func (d *Display) point(w *window, p image.Point) {
	if w == nil {
		return
	}
	w.inside = p.X >= 0
	hover := w.card.HitAt(p)
	if hover == w.hover {
		return
	}
	w.hover = hover
	d.paint(w)
}

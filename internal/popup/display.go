// display.go holds edgeMargin.

package popup

import (
	"fmt"
	"image"
	"log/slog"
	"sync"
	"time"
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

// winID names one window of a backend.
type winID uint32

// backend is the part of a window system that the cards need. The X11 one
// is in xserver.go. A test uses a fake.
type backend interface {
	// create makes an unmapped window with no frame and no margin.
	create(size image.Point, name string) (winID, error)
	// place moves and sizes a window and puts it above the others.
	place(w winID, r image.Rectangle)
	setShown(w winID, shown bool)
	destroy(w winID)
	paint(w winID, img *image.RGBA)
	// settle returns when the window system did every request so far.
	settle() error
	close()
}

// The kinds of input that a backend reports.
const (
	inExpose = iota
	inMove
	inLeave
	inPress
	inRelease
)

// input is one thing that happened on a window. At is in window coordinates.
type input struct {
	win  winID
	kind int
	at   image.Point
}

type window struct {
	id      string
	win     winID
	card    *Card
	hover   int
	pressed int
	inside  bool
	size    image.Point
	mapped  bool
	timer   *time.Timer
}

// Display is the stack of cards on one screen.
type Display struct {
	b      backend
	fonts  *Fonts
	area   image.Rectangle
	clicks chan Click

	mu    sync.Mutex
	cards map[string]*window
	byWin map[winID]*window
	order []string
}

func newDisplay(b backend, fonts *Fonts, area image.Rectangle) *Display {
	return &Display{
		b: b, fonts: fonts, area: area,
		clicks: make(chan Click, 32),
		cards:  map[string]*window{},
		byWin:  map[winID]*window{},
	}
}

// Clicks delivers the clicks. The channel closes when the display goes away.
func (d *Display) Clicks() <-chan Click { return d.clicks }

// Scale is the factor every card size is drawn at.
func (d *Display) Scale() float64 { return d.fonts.scale }

// Close ends the connection. Every card goes with it.
func (d *Display) Close() error {
	d.b.close()
	return nil
}

// Show puts up the card for id, or replaces the one it has. A ttl over zero
// takes the card down after that long.
func (d *Display) Show(id string, c Content, ttl time.Duration) error {
	card := Layout(c, d.fonts)
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.cards[id]
	if !ok {
		win, err := d.b.create(card.Size, "beacon: "+id)
		if err != nil {
			return fmt.Errorf("create the card window: %w", err)
		}
		w = &window{id: id, win: win, hover: -1, pressed: noPress}
		d.cards[id] = w
		d.byWin[win] = w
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
	return d.b.settle()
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
	d.b.destroy(w.win)
	delete(d.cards, id)
	delete(d.byWin, w.win)
	for i, o := range d.order {
		if o == id {
			d.order = append(d.order[:i], d.order[i+1:]...)
			break
		}
	}
	d.arrange()
	if err := d.b.settle(); err != nil {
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
				d.b.setShown(w.win, false)
				w.mapped = false
			}
			continue
		}
		d.b.place(w.win, image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)})
		w.size = size
		if !w.mapped {
			d.b.setShown(w.win, true)
			w.mapped = true
		}
		y += size.Y + f.px(stackGap)
	}
}

func (d *Display) paint(w *window) {
	if w.mapped {
		d.b.paint(w.win, w.card.Draw(w.hover))
	}
}

// handle applies one input from the backend.
func (d *Display) handle(in input) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w := d.byWin[in.win]
	if w == nil {
		return
	}
	switch in.kind {
	case inExpose:
		d.paint(w)
	case inMove:
		d.point(w, in.at, true)
	case inLeave:
		w.pressed = noPress
		d.point(w, image.Pt(-1, -1), false)
	case inPress:
		w.pressed = w.card.HitAt(in.at)
	case inRelease:
		pressed := w.pressed
		w.pressed = noPress
		hit := w.card.HitAt(in.at)
		if pressed == noPress || hit != pressed || !in.at.In(image.Rectangle{Max: w.size}) {
			return
		}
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
func (d *Display) point(w *window, p image.Point, inside bool) {
	w.inside = inside
	hover := w.card.HitAt(p)
	if hover == w.hover {
		return
	}
	w.hover = hover
	d.paint(w)
}

// pixels turns an image into the 32-bit rows an X server takes. lsb is the
// byte order of the server.
func pixels(img *image.RGBA, top, rows int, lsb bool, buf []byte) []byte {
	width := img.Rect.Dx()
	buf = buf[:0]
	for y := top; y < top+rows; y++ {
		src := img.Pix[y*img.Stride : y*img.Stride+width*4]
		for x := 0; x < width*4; x += 4 {
			if lsb {
				buf = append(buf, src[x+2], src[x+1], src[x], 0)
			} else {
				buf = append(buf, 0, src[x], src[x+1], src[x+2])
			}
		}
	}
	return buf
}

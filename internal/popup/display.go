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

// HoverLinger is the countdown a card gets when the pointer leaves it.
const HoverLinger = time.Second

// pollEvery is how often the display reads the pointer while cards are up.
const pollEvery = 40 * time.Millisecond

// frameEvery is how often the display polls while a countdown runs, so the strip moves smoothly.
const frameEvery = 16 * time.Millisecond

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
	// setInput says whether a window takes the pointer. With it off, a click goes to the window under the card.
	setInput(w winID, on bool)
	// pointer is where the pointer is on the screen, and whether Ctrl is down.
	pointer() (image.Point, bool, error)
	// seeThrough reports whether the screen shows through a faint pixel.
	seeThrough() bool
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

// window is one card on the screen. A card is closed until the pointer is on
// it with Ctrl down. card is the layout that shows now: rest or full.
type window struct {
	id         string
	win        winID
	rest, full *Card
	card       *Card
	open       bool
	hover      int
	pressed    int
	rect       image.Rectangle
	mapped     bool
	// ttl is the length of the countdown that runs. Zero: the card stays.
	ttl  time.Duration
	ends time.Time
	// held: the pointer is on the card, so its clock stands still.
	held bool
	// barPx is the countdown width that the last paint drew.
	barPx int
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
	// active is the id of the open card, or empty.
	active string
	see    bool
}

func newDisplay(b backend, fonts *Fonts, area image.Rectangle) *Display {
	return &Display{
		b: b, fonts: fonts, area: area, see: b.seeThrough(),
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
	rest, full := Layout(c, d.fonts, false), Layout(c, d.fonts, true)
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.cards[id]
	if !ok {
		win, err := d.b.create(rest.Size, "beacon: "+id)
		if err != nil {
			return fmt.Errorf("create the card window: %w", err)
		}
		d.b.setInput(win, false)
		w = &window{id: id, win: win, hover: -1, pressed: noPress}
		d.cards[id] = w
		d.byWin[win] = w
		d.order = append(d.order, id)
	}
	w.rest, w.full = rest, full
	w.card = rest
	if w.open {
		w.card = full
	}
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
	if d.active == id {
		d.active = ""
	}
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
	if w.open {
		w.timer = time.AfterFunc(HoverHold, func() { d.expire(id) })
		return
	}
	d.hide(id)
}

// arrange stacks the closed cards down from the top right corner. A card with
// no room left stays unmapped until one above it goes. The open card keeps
// its place, grows down over the cards under it, and is placed last, on top.
func (d *Display) arrange() {
	f := d.fonts
	y := d.area.Min.Y + f.px(edgeMargin)
	var top *window
	for _, id := range d.order {
		w := d.cards[id]
		size := w.rest.Size
		x := d.area.Max.X - f.px(edgeMargin) - size.X
		if y+size.Y > d.area.Max.Y {
			if w.mapped {
				d.b.setShown(w.win, false)
				w.mapped = false
			}
			continue
		}
		w.rect = image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}
		if w.open {
			// An open card that reaches past the bottom moves up to fit.
			at := image.Pt(x, max(min(y, d.area.Max.Y-w.full.Size.Y), d.area.Min.Y))
			w.rect = image.Rectangle{Min: at, Max: at.Add(w.full.Size)}
			top = w
		} else {
			d.b.place(w.win, w.rect)
		}
		if !w.mapped {
			d.b.setShown(w.win, true)
			w.mapped = true
		}
		y += size.Y + f.px(stackGap)
	}
	if top != nil {
		d.b.place(top.win, top.rect)
	}
}

func (d *Display) paint(w *window) {
	if w.mapped {
		d.b.paint(w.win, w.card.Draw(w.hover, d.see))
	}
}

// poll reads the pointer and opens or closes a card to match. The caller
// runs it on a ticker: a closed card takes no input, so no event says that
// the pointer is on it.
func (d *Display) poll() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.cards) == 0 {
		return nil
	}
	p, ctrl, err := d.b.pointer()
	if err != nil {
		return err
	}
	if see := d.b.seeThrough(); see != d.see {
		d.see = see
		for _, w := range d.cards {
			d.paint(w)
		}
	}
	d.track(p, ctrl)
	return d.b.settle()
}

// track opens the card under the pointer while Ctrl is down, and closes the
// open card when the pointer leaves it or Ctrl goes up.
func (d *Display) track(p image.Point, ctrl bool) {
	over := ""
	if cur := d.cards[d.active]; ctrl && cur != nil && cur.mapped && p.In(cur.rect) {
		over = d.active
	} else if ctrl {
		for _, id := range d.order {
			if w := d.cards[id]; w.mapped && p.In(w.rect) {
				over = id
				break
			}
		}
	}
	if over == d.active {
		return
	}
	if w := d.cards[d.active]; w != nil {
		w.open, w.card, w.hover, w.pressed = false, w.rest, -1, noPress
		d.b.setInput(w.win, false)
		defer d.paint(w)
	}
	d.active = over
	if w := d.cards[over]; w != nil {
		w.open, w.card = true, w.full
		w.hover = w.card.HitAt(p.Sub(w.rect.Min))
		d.b.setInput(w.win, true)
		defer d.paint(w)
	}
	d.arrange()
}

// handle applies one input from the backend.
func (d *Display) handle(in input) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w := d.byWin[in.win]
	if w == nil {
		return
	}
	if in.kind == inExpose {
		d.paint(w)
		return
	}
	// A closed card takes no click, whatever the window system sends.
	if !w.open {
		return
	}
	switch in.kind {
	case inMove:
		d.point(w, in.at)
	case inLeave:
		w.pressed = noPress
		d.point(w, image.Pt(-1, -1))
	case inPress:
		w.pressed = w.card.HitAt(in.at)
	case inRelease:
		pressed := w.pressed
		w.pressed = noPress
		hit := w.card.HitAt(in.at)
		if pressed == noPress || hit != pressed || !in.at.In(image.Rectangle{Max: w.rect.Size()}) {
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
func (d *Display) point(w *window, p image.Point) {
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
				buf = append(buf, src[x+2], src[x+1], src[x], src[x+3])
			} else {
				buf = append(buf, src[x+3], src[x], src[x+1], src[x+2])
			}
		}
	}
	return buf
}

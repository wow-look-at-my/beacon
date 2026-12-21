// Package popup draws beacon's own notification cards and shows them in
// plain windows: X11 windows, or AppKit panels on macOS. A window is exactly
// as large as its card, so a click beside a card reaches what is under it.
package popup

import (
	"image"
	"image/color"
	"image/draw"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Content is what one card shows. Every part but the title is optional.
type Content struct {
	Accent color.RGBA
	Title  string
	// Note is short text at the right end of the title row.
	Note    string
	Body    string
	Bar     *Bar
	Buttons []Button
	// Dim draws the title in a weak color. It marks a card for something that is over.
	Dim bool
}

// Bar is how far work is. Known is false for work whose end is not known.
type Bar struct {
	Fraction float64
	Known    bool
}

// Button is one button. A click reports its Action.
type Button struct {
	Label  string
	Action string
}

// ActionClose is the action of the cross in the corner of every card.
const ActionClose = "close"

// Card sizes at one scale, in pixels.
const (
	cardWidth  = 340
	pad        = 8
	gap        = 6
	barHeight  = 3
	btnHeight  = 20
	btnPad     = 8
	closeSize  = 14
	titleSize  = 13
	bodySize   = 12
	bodyLines  = 3
	borderSize = 1
)

// Its text stays solid.
const restAlpha = 128

const doneShare = 45

var (
	colBack   = color.RGBA{0x1f, 0x20, 0x24, 0xff}
	colBorder = color.RGBA{0x3c, 0x3e, 0x45, 0xff}
	colTitle  = color.RGBA{0xf2, 0xf2, 0xf2, 0xff}
	colBody   = color.RGBA{0xe4, 0xe6, 0xea, 0xff}
	colDim    = color.RGBA{0x9a, 0x9d, 0xa6, 0xff}
	colTrack  = color.RGBA{0x3c, 0x3e, 0x45, 0xff}
	colButton = color.RGBA{0x2f, 0x31, 0x38, 0xff}
	colHover  = color.RGBA{0x4a, 0x4d, 0x57, 0xff}
)

// Fonts holds the faces for one scale.
type Fonts struct {
	scale float64
	title font.Face
	body  font.Face
}

// NewFonts loads the faces. A scale of multiple draws every size twice as large.
func NewFonts(scale float64) (*Fonts, error) {
	face := func(ttf []byte, size float64) (font.Face, error) {
		f, err := opentype.Parse(ttf)
		if err != nil {
			return nil, err
		}
		return opentype.NewFace(f, &opentype.FaceOptions{Size: size * scale, DPI: 72, Hinting: font.HintingFull})
	}
	title, err := face(gobold.TTF, titleSize)
	if err != nil {
		return nil, err
	}
	body, err := face(goregular.TTF, bodySize)
	if err != nil {
		return nil, err
	}
	return &Fonts{scale: scale, title: title, body: body}, nil
}

func (f *Fonts) px(n int) int { return int(float64(n)*f.scale + 0.5) }

func width(face font.Face, s string) int { return font.MeasureString(face, s).Ceil() }

func lineHeight(face font.Face) int { return face.Metrics().Height.Ceil() }

// fit cuts s to at most max pixels and marks the cut.
func fit(face font.Face, s string, max int) string {
	if width(face, s) <= max {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && width(face, string(r)+"…") > max {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ") + "…"
}

// wrap breaks s into at most limit lines of at most max pixels. The last
// line carries a mark when text is left over.
func wrap(face font.Face, s string, max, limit int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			next := word
			if line != "" {
				next = line + " " + word
			}
			if width(face, next) <= max {
				line = next
				continue
			}
			if line != "" {
				lines = append(lines, line)
			}
			line = word
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] = fit(face, lines[limit-1]+" …", max)
	}
	for i := range lines {
		lines[i] = fit(face, lines[i], max)
	}
	return lines
}

// Hit is one place on a card that takes a click.
type Hit struct {
	Rect   image.Rectangle
	Action string
	label  string
}

// Card is a laid-out Content: its size and every place that takes a click.
type Card struct {
	Size image.Point
	Hits []Hit

	c             Content
	f             *Fonts
	open          bool
	title, note   string
	notePos       image.Point
	body          []string
	titleY, bodyY int
	// done is the part of the back that shows work done. strip is the bottom edge of work with no known end.
	done, strip image.Rectangle
}

// Layout places the parts of c. A closed card is the title row alone and
// takes no click. An open card adds the cross (the first hit), the body and
// the buttons.
func Layout(c Content, f *Fonts, open bool) *Card {
	k := &Card{c: c, f: f, open: open}
	w := f.px(cardWidth)
	left := f.px(pad)
	right := w - f.px(pad)
	inner := right - left
	cs := f.px(closeSize)
	y := f.px(pad)
	row := max(lineHeight(f.title), cs)

	end := right
	if open {
		k.Hits = append(k.Hits, Hit{Rect: image.Rect(right-cs, y, right, y+cs), Action: ActionClose})
		end -= cs + f.px(gap)
	}
	if c.Note != "" {
		k.note = fit(f.body, c.Note, (end-left)/2)
		end -= width(f.body, k.note)
		k.notePos = image.Pt(end, y+(row-lineHeight(f.body))/2)
		end -= f.px(gap)
	}
	k.title = fit(f.title, c.Title, end-left)
	k.titleY = y
	y += row
	if open && c.Body != "" {
		k.body = wrap(f.body, c.Body, inner, bodyLines)
		y += f.px(gap) / 2
		k.bodyY = y
		y += len(k.body) * lineHeight(f.body)
	}
	if open && len(c.Buttons) > 0 {
		y += f.px(gap)
		x := left
		for _, b := range c.Buttons {
			bw := width(f.body, b.Label) + 2*f.px(btnPad)
			if x > left && x+bw > right {
				x = left
				y += f.px(btnHeight) + f.px(gap)/2
			}
			bw = min(bw, inner)
			k.Hits = append(k.Hits, Hit{Rect: image.Rect(x, y, x+bw, y+f.px(btnHeight)), Action: b.Action, label: fit(f.body, b.Label, bw-2*f.px(btnPad))})
			x += bw + f.px(gap)
		}
		y += f.px(btnHeight)
	}
	k.Size = image.Pt(w, y+f.px(pad))
	switch {
	case c.Bar == nil:
	case c.Bar.Known:
		k.done = image.Rect(0, 0, int(float64(w)*min(max(c.Bar.Fraction, 0), 1)+0.5), k.Size.Y)
	default:
		k.strip = image.Rect(0, k.Size.Y-f.px(barHeight), w, k.Size.Y)
	}
	return k
}

func (k *Card) HitAt(p image.Point) int {
	for i, h := range k.Hits {
		if p.In(h.Rect) {
			return i
		}
	}
	return -1
}

func fill(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func text(img *image.RGBA, face font.Face, x, top int, s string, c color.RGBA) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face}
	d.Dot = fixed.P(x, top+face.Metrics().Ascent.Ceil())
	d.DrawString(s)
}

// faint scales a solid color to alpha a. The result is premultiplied, as
// image.RGBA and an ARGB window both hold it.
func faint(c color.RGBA, a uint8) color.RGBA {
	s := func(v uint8) uint8 { return uint8((int(v)*int(a) + 127) / 255) }
	return color.RGBA{s(c.R), s(c.G), s(c.B), a}
}

// doneColor is the back of the done part: the accent mixed into the back.
func doneColor(accent color.RGBA) color.RGBA {
	m := func(a, b uint8) uint8 { return uint8((int(a)*doneShare + int(b)*(100-doneShare) + 50) / 100) }
	return color.RGBA{m(accent.R, colBack.R), m(accent.G, colBack.G), m(accent.B, colBack.B), 0xff}
}

// CountdownWidth is the width in pixels of the countdown strip when the share
// left of the card's time is left.
func (k *Card) CountdownWidth(left float64) int {
	if left <= 0 {
		return 0
	}
	return int(float64(k.Size.X)*min(left, 1) + 0.5)
}

// Draw paints the card. With see set, the back of a closed card lets the
// screen under it show. The text is solid on every card. With left over zero,
// a strip along the bottom edge shows the share of the card's time that is left.
func (k *Card) Draw(hover int, see bool, left float64) *image.RGBA {
	f := k.f
	a := uint8(0xff)
	if see && !k.open {
		a = restAlpha
	}
	img := image.NewRGBA(image.Rectangle{Max: k.Size})
	all := img.Bounds()
	fill(img, all, faint(colBack, a))
	fill(img, k.done, faint(doneColor(k.c.Accent), a))
	k.drawStrip(img, a)
	b := f.px(borderSize)
	edge := faint(colBorder, a)
	fill(img, image.Rect(0, 0, all.Max.X, b), edge)
	fill(img, image.Rect(0, all.Max.Y-b, all.Max.X, all.Max.Y), edge)
	fill(img, image.Rect(0, 0, b, all.Max.Y), edge)
	fill(img, image.Rect(all.Max.X-b, 0, all.Max.X, all.Max.Y), edge)
	if cw := k.CountdownWidth(left); cw > 0 {
		fill(img, image.Rect(0, all.Max.Y-f.px(barHeight), cw, all.Max.Y), k.c.Accent)
	}
	x := f.px(pad)

	title := colTitle
	if k.c.Dim {
		title = colDim
	}
	text(img, f.title, x, k.titleY, k.title, title)
	text(img, f.body, k.notePos.X, k.notePos.Y, k.note, colBody)
	for i, line := range k.body {
		text(img, f.body, x, k.bodyY+i*lineHeight(f.body), line, colBody)
	}
	for i, h := range k.Hits {
		if h.Action == ActionClose {
			k.drawCross(img, h.Rect, i == hover)
			continue
		}
		back := colButton
		if i == hover {
			back = colHover
		}
		fill(img, h.Rect, colBorder)
		fill(img, h.Rect.Inset(b), back)
		tx := h.Rect.Min.X + (h.Rect.Dx()-width(f.body, h.label))/2
		ty := h.Rect.Min.Y + (h.Rect.Dy()-lineHeight(f.body))/2
		text(img, f.body, tx, ty, h.label, colTitle)
	}
	return img
}

// drawStrip paints work with no known end: blocks along the bottom edge.
func (k *Card) drawStrip(img *image.RGBA, a uint8) {
	if k.strip.Empty() {
		return
	}
	fill(img, k.strip, faint(colTrack, a))
	step := k.strip.Dy() * 2
	for x := k.strip.Min.X; x < k.strip.Max.X; x += step * 2 {
		fill(img, image.Rect(x, k.strip.Min.Y, min(x+step, k.strip.Max.X), k.strip.Max.Y), faint(k.c.Accent, a))
	}
}

func (k *Card) drawCross(img *image.RGBA, r image.Rectangle, hover bool) {
	if hover {
		fill(img, r, colHover)
	}
	in := r.Inset(r.Dx() / 4)
	thick := max(k.f.px(1), 1)
	for i := 0; i < in.Dx(); i++ {
		fill(img, image.Rect(in.Min.X+i, in.Min.Y+i, in.Min.X+i+thick, in.Min.Y+i+thick), colBody)
		fill(img, image.Rect(in.Max.X-1-i, in.Min.Y+i, in.Max.X-1-i+thick, in.Min.Y+i+thick), colBody)
	}
}

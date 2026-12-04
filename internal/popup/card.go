// Package popup draws beacon's own notification cards and shows them in
// plain X11 windows. A window is exactly as large as its card, so a click
// beside a card reaches what is under it.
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
	Accent  color.RGBA
	Title   string
	Body    string
	Bar     *Bar
	Buttons []Button
}

// Bar is a progress bar. Known is false for work whose end is not known.
type Bar struct {
	Fraction float64
	Known    bool
	Text     string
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

var (
	colBack   = color.RGBA{0x1f, 0x20, 0x24, 0xff}
	colBorder = color.RGBA{0x3c, 0x3e, 0x45, 0xff}
	colTitle  = color.RGBA{0xf2, 0xf2, 0xf2, 0xff}
	colBody   = color.RGBA{0xb8, 0xbb, 0xc2, 0xff}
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
	title         string
	body          []string
	titleY, bodyY int
	bar           image.Rectangle
	barText       image.Point
}

// Layout places the parts of c. The cross is the first hit.
func Layout(c Content, f *Fonts) *Card {
	k := &Card{c: c, f: f}
	w := f.px(cardWidth)
	left := f.px(pad)
	right := w - f.px(pad)
	inner := right - left
	cs := f.px(closeSize)
	k.Hits = append(k.Hits, Hit{Rect: image.Rect(right-cs, f.px(pad), right, f.px(pad)+cs), Action: ActionClose})

	y := f.px(pad)
	// The bar is the bottom edge of the card. Its text goes to the right end of
	// the first body line, or of the title row when there is no body.
	note := 0
	if c.Bar != nil && c.Bar.Text != "" {
		note = width(f.body, c.Bar.Text) + f.px(gap)
	}
	titleRoom := inner - cs - f.px(gap)
	if c.Body == "" {
		titleRoom -= note
		k.barText = image.Pt(right-cs-note, y+(max(lineHeight(f.title), cs)-lineHeight(f.body))/2)
	}
	k.title = fit(f.title, c.Title, titleRoom)
	k.titleY = y
	y += max(lineHeight(f.title), cs)
	if c.Body != "" {
		k.body = wrap(f.body, c.Body, inner-note, bodyLines)
		y += f.px(gap) / 2
		k.bodyY = y
		k.barText = image.Pt(right-note+f.px(gap), y)
		y += len(k.body) * lineHeight(f.body)
	}
	if len(c.Buttons) > 0 {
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
	if c.Bar != nil {
		k.Size.Y += f.px(barHeight) - f.px(borderSize)
		k.bar = image.Rect(0, k.Size.Y-f.px(barHeight), w, k.Size.Y)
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

// Draw paints the card.
func (k *Card) Draw(hover int) *image.RGBA {
	f := k.f
	img := image.NewRGBA(image.Rectangle{Max: k.Size})
	fill(img, img.Bounds(), colBorder)
	b := f.px(borderSize)
	fill(img, img.Bounds().Inset(b), colBack)
	left := f.px(pad)

	text(img, f.title, left, k.titleY, k.title, colTitle)
	for i, line := range k.body {
		text(img, f.body, left, k.bodyY+i*lineHeight(f.body), line, colBody)
	}
	if k.c.Bar != nil {
		k.drawBar(img)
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

func (k *Card) drawBar(img *image.RGBA) {
	bar := k.c.Bar
	fill(img, k.bar, colTrack)
	if bar.Known {
		done := k.bar
		done.Max.X = done.Min.X + int(float64(k.bar.Dx())*min(max(bar.Fraction, 0), 1)+0.5)
		fill(img, done, k.c.Accent)
	} else {
		// Work with no known end shows as blocks along the whole track.
		step := k.bar.Dy() * 2
		for x := k.bar.Min.X; x < k.bar.Max.X; x += step * 2 {
			fill(img, image.Rect(x, k.bar.Min.Y, min(x+step, k.bar.Max.X), k.bar.Max.Y), k.c.Accent)
		}
	}
	if bar.Text != "" {
		text(img, k.f.body, k.barText.X, k.barText.Y, bar.Text, colBody)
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

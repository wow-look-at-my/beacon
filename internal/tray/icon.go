// icon.go holds colorPage.

package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strconv"
)

// Icon colors by state.
var (
	colorPage   = color.RGBA{0xd9, 0x2d, 0x20, 0xff}
	colorBanner = color.RGBA{0xe8, 0x8a, 0x10, 0xff}
	colorBadge  = color.RGBA{0x2f, 0x7d, 0xe1, 0xff}
	colorQuiet  = color.RGBA{0x7a, 0x7a, 0x7a, 0xff}
	colorClear  = color.RGBA{0x3c, 0xa5, 0x5c, 0xff}
	colorText   = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

// glyphs is a 3x5 bitmap font for the count. Each row is a few bits, high
// bit on the left.
var glyphs = map[rune][5]uint8{
	'0': {7, 5, 5, 5, 7}, '1': {2, 6, 2, 2, 7}, '2': {7, 1, 7, 4, 7},
	'3': {7, 1, 7, 1, 7}, '4': {5, 5, 7, 1, 1}, '5': {7, 4, 7, 1, 7},
	'6': {7, 4, 7, 5, 7}, '7': {7, 1, 1, 1, 1}, '8': {7, 5, 7, 5, 7},
	'9': {7, 5, 7, 1, 7}, '+': {0, 2, 7, 2, 0}, '!': {2, 2, 2, 0, 2},
}

const iconSize = 64

// IconSpec says what the icon shows.
type IconSpec struct {
	Fill  color.RGBA
	Ring  bool
	Label string
}

// RenderIcon draws a filled disc, or a ring, with a label in the middle.
func RenderIcon(s IconSpec) []byte {
	img := image.NewRGBA(image.Rect(0, 0, iconSize, iconSize))
	c := float64(iconSize-1) / 2
	outer := c - 1
	inner := outer - 9
	for y := range iconSize {
		for x := range iconSize {
			dx, dy := float64(x)-c, float64(y)-c
			d := dx*dx + dy*dy
			if d > outer*outer {
				continue
			}
			if s.Ring && d < inner*inner {
				continue
			}
			img.SetRGBA(x, y, s.Fill)
		}
	}
	drawLabel(img, s.Label, s.Fill, s.Ring)
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func drawLabel(img *image.RGBA, label string, fill color.RGBA, ring bool) {
	if label == "" {
		return
	}
	scale := 7
	if len(label) > 1 {
		scale = 5
	}
	gw, gap := 3*scale, scale
	w := len(label)*gw + (len(label)-1)*gap
	x0 := (iconSize - w) / 2
	y0 := (iconSize - 5*scale) / 2
	ink := colorText
	if ring {
		ink = fill
	}
	for i, r := range label {
		g, ok := glyphs[r]
		if !ok {
			continue
		}
		gx := x0 + i*(gw+gap)
		for row := range 5 {
			for col := range 3 {
				if g[row]&(4>>col) == 0 {
					continue
				}
				for py := range scale {
					for px := range scale {
						img.SetRGBA(gx+col*scale+px, y0+row*scale+py, ink)
					}
				}
			}
		}
	}
}

func countLabel(n int) string {
	switch {
	case n <= 0:
		return ""
	case n > 9:
		return "9+"
	}
	return strconv.Itoa(n)
}

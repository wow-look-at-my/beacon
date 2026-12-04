package popup

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/go-containers/set"
)

var accent = color.RGBA{0xd9, 0x2d, 0x20, 0xff}

func fonts(t *testing.T, scale float64) *Fonts {
	t.Helper()
	f, err := NewFonts(scale)
	require.NoError(t, err)
	return f
}

func TestLayoutGrowsWithItsParts(t *testing.T) {
	f := fonts(t, 1)
	plain := Layout(Content{Accent: accent, Title: "disk full"}, f)
	assert.Equal(t, cardWidth, plain.Size.X)
	require.Len(t, plain.Hits, 1, "a bare card has only the cross")
	assert.Equal(t, ActionClose, plain.Hits[0].Action)

	body := Layout(Content{Accent: accent, Title: "disk full", Body: "sda1 is at 99%"}, f)
	assert.Greater(t, body.Size.Y, plain.Size.Y)
	bar := Layout(Content{Accent: accent, Title: "disk full", Body: "sda1 is at 99%", Bar: &Bar{Fraction: 0.5, Known: true, Text: "50%"}}, f)
	assert.Greater(t, bar.Size.Y, body.Size.Y)
	full := Layout(Content{Accent: accent, Title: "allow it?", Buttons: []Button{{"Allow", "choice:Allow"}, {"Deny", "choice:Deny"}}}, f)
	assert.Greater(t, full.Size.Y, plain.Size.Y)
	require.Len(t, full.Hits, 3)

	bounds := image.Rectangle{Max: full.Size}
	for _, h := range full.Hits {
		assert.True(t, h.Rect.In(bounds), "every hit is inside the card: %v", h.Rect)
	}
	assert.False(t, full.Hits[1].Rect.Overlaps(full.Hits[2].Rect))
	allow := full.Hits[1].Rect
	assert.Equal(t, 1, full.HitAt(allow.Min))
	assert.Equal(t, 1, full.HitAt(allow.Max.Sub(image.Pt(1, 1))), "the last pixel of a button is the button")
	assert.Equal(t, -1, full.HitAt(allow.Max), "the pixel after it is not")
	assert.Equal(t, -1, full.HitAt(image.Pt(2, 2)))
}

func TestLayoutScales(t *testing.T) {
	c := Content{Accent: accent, Title: "allow it?", Body: "rm -rf build", Buttons: []Button{{"Allow", "a"}}}
	one, two := Layout(c, fonts(t, 1)), Layout(c, fonts(t, 2))
	assert.Equal(t, 2*one.Size.X, two.Size.X)
	assert.InDelta(t, 2*one.Size.Y, two.Size.Y, 4)
}

func TestLongTextIsCutAndButtonsWrap(t *testing.T) {
	f := fonts(t, 1)
	long := strings.Repeat("word after ", 80)
	k := Layout(Content{Accent: accent, Title: long, Body: long}, f)
	assert.Contains(t, k.title, "…")
	require.Len(t, k.body, bodyLines)
	assert.Contains(t, k.body[bodyLines-1], "…")
	inner := cardWidth - stripe - 2*pad
	for _, line := range k.body {
		assert.LessOrEqual(t, width(f.body, line), inner)
	}

	var many []Button
	for _, l := range []string{"production-eu-west", "production-us-east", "staging-eu-west", "staging-us-east"} {
		many = append(many, Button{Label: l, Action: l})
	}
	w := Layout(Content{Accent: accent, Title: "where?", Buttons: many}, f)
	rows := set.New[int]()
	for _, h := range w.Hits[1:] {
		rows.Add(h.Rect.Min.Y)
		assert.LessOrEqual(t, h.Rect.Max.X, cardWidth-pad)
	}
	assert.Greater(t, rows.Len(), 1, "buttons that do not fit go to a new row")
}

func TestDrawPaintsTheBarAndTheHover(t *testing.T) {
	f := fonts(t, 1)
	k := Layout(Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 0.25, Known: true}, Buttons: []Button{{"Stop", "stop"}}}, f)
	img := k.Draw(-1)
	assert.Equal(t, image.Rectangle{Max: k.Size}, img.Bounds())
	mid := (k.bar.Min.Y + k.bar.Max.Y) / 2
	at := func(frac float64) color.RGBA {
		return img.RGBAAt(k.bar.Min.X+int(float64(k.bar.Dx())*frac), mid)
	}
	assert.Equal(t, accent, at(0.1), "the done part has the accent color")
	assert.Equal(t, colTrack, at(0.6), "the rest is track")
	assert.Equal(t, accent, img.RGBAAt(1, k.Size.Y/2), "the stripe has the accent color")

	corner := k.Hits[1].Rect.Min.Add(image.Pt(2, 2))
	assert.Equal(t, colButton, img.RGBAAt(corner.X, corner.Y))
	assert.Equal(t, colHover, k.Draw(1).RGBAAt(corner.X, corner.Y), "the button under the pointer is lit")

	open := Layout(Content{Accent: accent, Title: "Working", Bar: &Bar{}}, f)
	oimg := open.Draw(-1)
	omid := (open.bar.Min.Y + open.bar.Max.Y) / 2
	seen := set.New[color.RGBA]()
	for x := open.bar.Min.X; x < open.bar.Max.X; x++ {
		seen.Add(oimg.RGBAAt(x, omid))
	}
	assert.True(t, seen.Contains(accent) && seen.Contains(colTrack), "work with no known end shows blocks along the track")
}

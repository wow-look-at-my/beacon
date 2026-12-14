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
	plain := Layout(Content{Accent: accent, Title: "disk full"}, f, true)
	assert.Equal(t, cardWidth, plain.Size.X)
	require.Len(t, plain.Hits, 1, "a bare card has only the cross")
	assert.Equal(t, ActionClose, plain.Hits[0].Action)

	body := Layout(Content{Accent: accent, Title: "disk full", Body: "sda1 is at 99%"}, f, true)
	assert.Greater(t, body.Size.Y, plain.Size.Y)
	bar := Layout(Content{Accent: accent, Title: "disk full", Body: "sda1 is at 99%", Note: "50%", Bar: &Bar{Fraction: 0.5, Known: true}}, f, true)
	assert.Equal(t, body.Size.Y, bar.Size.Y, "the progress is the back of the card: it adds no row")
	full := Layout(Content{Accent: accent, Title: "allow it?", Buttons: []Button{{"Allow", "choice:Allow"}, {"Deny", "choice:Deny"}}}, f, true)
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

func TestAClosedCardIsTheTitleRowAlone(t *testing.T) {
	f := fonts(t, 1)
	c := Content{Accent: accent, Title: "unreal-engine-sdk #102", Note: "22m left · 0%", Body: "building", Bar: &Bar{Known: true}, Buttons: []Button{{"Stop", "stop"}}}
	closed, open := Layout(c, f, false), Layout(c, f, true)
	bare := Layout(Content{Accent: accent, Title: "x"}, f, false)
	assert.Equal(t, bare.Size, closed.Size, "the body and the buttons add nothing to a closed card")
	assert.Empty(t, closed.Hits, "a closed card has no cross and no button")
	assert.Empty(t, closed.body)
	assert.Greater(t, open.Size.Y, closed.Size.Y)
	require.Len(t, open.Hits, 2)

	right := cardWidth - pad
	assert.Equal(t, right, closed.notePos.X+width(f.body, closed.note), "the note of a closed card ends at the right padding")
	assert.LessOrEqual(t, open.notePos.X+width(f.body, open.note), open.Hits[0].Rect.Min.X-gap, "the note of an open card stays left of the cross")
	assert.Equal(t, closed.titleY, open.titleY, "the title does not move when the card opens")

	long := Layout(Content{Accent: accent, Title: strings.Repeat("a long title ", 9), Note: strings.Repeat("a long note ", 9)}, f, false)
	assert.Contains(t, long.title, "…")
	assert.Contains(t, long.note, "…")
	assert.LessOrEqual(t, pad+width(f.title, long.title), long.notePos.X-gap, "the title is cut to keep clear of the note")
	assert.LessOrEqual(t, long.notePos.X+width(f.body, long.note), right)
}

func TestLayoutScales(t *testing.T) {
	c := Content{Accent: accent, Title: "allow it?", Body: "rm -rf build", Buttons: []Button{{"Allow", "a"}}}
	one, two := Layout(c, fonts(t, 1), true), Layout(c, fonts(t, 2), true)
	assert.Equal(t, 2*one.Size.X, two.Size.X)
	assert.InDelta(t, 2*one.Size.Y, two.Size.Y, 4)
}

func TestLongTextIsCutAndButtonsWrap(t *testing.T) {
	f := fonts(t, 1)
	long := strings.Repeat("word after ", 80)
	k := Layout(Content{Accent: accent, Title: long, Body: long}, f, true)
	assert.Contains(t, k.title, "…")
	require.Len(t, k.body, bodyLines)
	assert.Contains(t, k.body[bodyLines-1], "…")
	inner := cardWidth - 2*pad
	for _, line := range k.body {
		assert.LessOrEqual(t, width(f.body, line), inner)
	}

	var many []Button
	for _, l := range []string{"production-eu-west", "production-us-east", "staging-eu-west", "staging-us-east"} {
		many = append(many, Button{Label: l, Action: l})
	}
	w := Layout(Content{Accent: accent, Title: "where?", Buttons: many}, f, true)
	rows := set.New[int]()
	for _, h := range w.Hits[1:] {
		rows.Add(h.Rect.Min.Y)
		assert.LessOrEqual(t, h.Rect.Max.X, cardWidth-pad)
	}
	assert.Greater(t, rows.Len(), 1, "buttons that do not fit go to a new row")
}

func TestDrawPaintsTheHover(t *testing.T) {
	f := fonts(t, 1)
	k := Layout(Content{Accent: accent, Title: "Building", Buttons: []Button{{"Stop", "stop"}}}, f, true)
	img := k.Draw(-1, true, 0)
	assert.Equal(t, image.Rectangle{Max: k.Size}, img.Bounds())
	corner := k.Hits[1].Rect.Min.Add(image.Pt(2, 2))
	assert.Equal(t, colButton, img.RGBAAt(corner.X, corner.Y))
	assert.Equal(t, colHover, k.Draw(1, true, 0).RGBAAt(corner.X, corner.Y), "the button under the pointer is lit")
}

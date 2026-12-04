package popup

import (
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheBarIsTheBottomEdgeOfTheCard(t *testing.T) {
	f := fonts(t, 1)
	plain := Layout(Content{Accent: accent, Title: "Building", Body: "linking"}, f)
	k := Layout(Content{Accent: accent, Title: "Building", Body: "linking", Bar: &Bar{Fraction: 0.5, Known: true, Text: "20/40 (50%)"}}, f)
	assert.Equal(t, image.Rect(0, k.Size.Y-barHeight, cardWidth, k.Size.Y), k.bar, "the bar runs from edge to edge along the bottom")
	assert.Equal(t, plain.Size.Y+barHeight-borderSize, k.Size.Y, "the bar adds no row and no padding")

	img := k.Draw(-1)
	last := k.Size.Y - 1
	assert.Equal(t, accent, img.RGBAAt(0, last), "the done part starts at the first pixel")
	assert.Equal(t, accent, img.RGBAAt(cardWidth/2-1, last))
	assert.Equal(t, colTrack, img.RGBAAt(cardWidth/2, last), "the rest is track")
	assert.Equal(t, colTrack, img.RGBAAt(cardWidth-1, last), "the track ends at the last pixel")
	assert.Equal(t, colBack, img.RGBAAt(cardWidth/2, k.bar.Min.Y-1), "the card is right above the bar")
	assert.Equal(t, colBorder, img.RGBAAt(0, k.Size.Y/2), "the left edge is the plain border")
}

func TestTheBarTextSitsOnATextRow(t *testing.T) {
	f := fonts(t, 1)
	note := "20/40 (50%)"
	right := cardWidth - pad

	withBody := Layout(Content{Accent: accent, Title: "Building", Body: "a step with a long name that reaches the right side of the card", Bar: &Bar{Known: true, Text: note}}, f)
	assert.Equal(t, withBody.bodyY, withBody.barText.Y, "the text is on the first body line")
	assert.Equal(t, right, withBody.barText.X+width(f.body, note), "it ends at the right padding")
	for _, line := range withBody.body {
		assert.LessOrEqual(t, pad+width(f.body, line), withBody.barText.X-gap, "the body keeps clear of it")
	}

	noBody := Layout(Content{Accent: accent, Title: "A title long enough to reach the cross in the corner of the card", Bar: &Bar{Known: true, Text: note}}, f)
	cross := noBody.Hits[0].Rect
	assert.Less(t, noBody.barText.Y, cross.Max.Y, "with no body the text is on the title row")
	assert.LessOrEqual(t, noBody.barText.X+width(f.body, note), cross.Min.X, "it stays left of the cross")
	assert.LessOrEqual(t, pad+width(f.title, noBody.title), noBody.barText.X, "the title is cut to keep clear of it")
	assert.Contains(t, noBody.title, "…")

	silent := Layout(Content{Accent: accent, Title: "Working", Bar: &Bar{}}, f)
	bare := Layout(Content{Accent: accent, Title: "Working"}, f)
	assert.Equal(t, bare.Size.Y+barHeight-borderSize, silent.Size.Y, "work with no known end has the edge and no text")
}

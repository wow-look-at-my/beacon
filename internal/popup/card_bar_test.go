package popup

import (
	"image"
	"image/color"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wow-look-at-my/go-containers/set"
)

func TestTheProgressIsTheBackOfTheCard(t *testing.T) {
	f := fonts(t, 1)
	c := Content{Accent: accent, Title: "Building", Body: "linking", Bar: &Bar{Fraction: 0.5, Known: true}}
	k := Layout(c, f, false)
	assert.Equal(t, image.Rect(0, 0, cardWidth/2, k.Size.Y), k.done, "the done part runs from the left edge over the whole height")
	done := doneColor(accent)
	assert.NotEqual(t, colBack, done)
	assert.NotEqual(t, accent, done, "the done part is the accent mixed into the back, so the text stays clear")

	// The row above the bottom border holds no text.
	row := k.Size.Y - 2
	img := k.Draw(-1, false, 0)
	assert.Equal(t, done, img.RGBAAt(borderSize, row), "the done part starts right after the border")
	assert.Equal(t, done, img.RGBAAt(cardWidth/2-1, row))
	assert.Equal(t, colBack, img.RGBAAt(cardWidth/2, row), "the rest is the plain back")
	assert.Equal(t, colBorder, img.RGBAAt(0, row), "the border is over the done part")
	assert.Equal(t, colBorder, img.RGBAAt(cardWidth-1, row))

	over := Layout(Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 1.7, Known: true}}, f, false)
	assert.Equal(t, cardWidth, over.done.Dx(), "a fraction over one fills the card and no more")
	under := Layout(Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: -1, Known: true}}, f, false)
	assert.True(t, under.done.Empty())
}

func TestAClosedCardLetsTheScreenShowAndKeepsItsTextSolid(t *testing.T) {
	f := fonts(t, 1)
	c := Content{Accent: accent, Title: "Building", Bar: &Bar{Fraction: 0.5, Known: true}}
	closed := Layout(c, f, false)
	row := closed.Size.Y - 2
	img := closed.Draw(-1, true, 0)
	assert.Equal(t, faint(doneColor(accent), restAlpha), img.RGBAAt(borderSize, row))
	assert.Equal(t, faint(colBack, restAlpha), img.RGBAAt(cardWidth/2, row))
	assert.Equal(t, faint(colBorder, restAlpha), img.RGBAAt(0, row))
	assert.Equal(t, uint8(restAlpha), img.RGBAAt(cardWidth/2, row).A)
	solid := 0
	for y := closed.titleY; y < closed.titleY+lineHeight(f.title); y++ {
		for x := pad; x < cardWidth/2; x++ {
			if img.RGBAAt(x, y) == colTitle {
				solid++
			}
		}
	}
	assert.Positive(t, solid, "the title is drawn solid on the faint back")

	assert.Equal(t, colBack, Layout(c, f, true).Draw(-1, true, 0).RGBAAt(cardWidth/2, row), "an open card is solid")
	assert.Equal(t, colBack, closed.Draw(-1, false, 0).RGBAAt(cardWidth/2, row), "with no compositor a closed card is solid too")

	assert.Equal(t, color.RGBA{0x80, 0x40, 0, 0x80}, faint(color.RGBA{0xff, 0x80, 0, 0xff}, 0x80), "a faint color is premultiplied")
}

func TestADimCardDrawsItsTitleWeak(t *testing.T) {
	f := fonts(t, 1)
	count := func(c Content, want color.RGBA) int {
		k := Layout(c, f, false)
		img := k.Draw(-1, false, 0)
		n := 0
		for y := k.titleY; y < k.titleY+lineHeight(f.title); y++ {
			for x := pad; x < cardWidth-pad; x++ {
				if img.RGBAAt(x, y) == want {
					n++
				}
			}
		}
		return n
	}
	dim := Content{Accent: accent, Title: "Building ABORTED", Dim: true}
	assert.Positive(t, count(dim, colDim))
	assert.Zero(t, count(dim, colTitle), "a dim card has no strong title")
	dim.Dim = false
	assert.Zero(t, count(dim, colDim))
	assert.Positive(t, count(dim, colTitle))
}

func TestWorkWithNoKnownEndShowsBlocksAlongTheBottom(t *testing.T) {
	f := fonts(t, 1)
	k := Layout(Content{Accent: accent, Title: "Working", Bar: &Bar{}}, f, false)
	bare := Layout(Content{Accent: accent, Title: "Working"}, f, false)
	assert.Equal(t, bare.Size, k.Size, "the blocks add no row")
	assert.True(t, k.done.Empty())
	assert.Equal(t, image.Rect(0, k.Size.Y-barHeight, cardWidth, k.Size.Y), k.strip)
	img := k.Draw(-1, false, 0)
	mid := (k.strip.Min.Y + k.strip.Max.Y) / 2
	seen := set.New[color.RGBA]()
	for x := borderSize; x < cardWidth-borderSize; x++ {
		seen.Add(img.RGBAAt(x, mid))
	}
	assert.True(t, seen.Contains(accent) && seen.Contains(colTrack), "work with no known end shows blocks along the track")
}

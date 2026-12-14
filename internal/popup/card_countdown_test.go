package popup

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheCountdownRunsAlongTheBottomEdge(t *testing.T) {
	f := fonts(t, 1)
	k := Layout(Content{Accent: accent, Title: "saved"}, f, false)
	bottom := k.Size.Y - 1

	assert.Equal(t, cardWidth, k.CountdownWidth(1))
	assert.Equal(t, cardWidth, k.CountdownWidth(1.5), "a share over one fills the card and no more")
	assert.Equal(t, cardWidth/2, k.CountdownWidth(0.5))
	assert.Zero(t, k.CountdownWidth(0))
	assert.Zero(t, k.CountdownWidth(-1))

	full := k.Draw(-1, false, 1)
	assert.Equal(t, accent, full.RGBAAt(0, bottom), "the strip covers the border")
	assert.Equal(t, accent, full.RGBAAt(cardWidth-1, bottom))
	assert.Equal(t, accent, full.RGBAAt(cardWidth/2, k.Size.Y-barHeight), "the strip is barHeight pixels high")
	assert.NotEqual(t, accent, full.RGBAAt(cardWidth/2, k.Size.Y-barHeight-1), "the strip is no higher")

	half := k.Draw(-1, false, 0.5)
	assert.Equal(t, accent, half.RGBAAt(cardWidth/2-1, bottom))
	assert.Equal(t, colBorder, half.RGBAAt(cardWidth/2, bottom), "the rest of the edge is the border")

	none := k.Draw(-1, false, 0)
	assert.Equal(t, colBorder, none.RGBAAt(cardWidth/2, bottom), "no time left draws no strip")
	assert.Equal(t, colBorder, none.RGBAAt(0, bottom))
}

func TestTheCountdownIsSolidOnAFaintCard(t *testing.T) {
	f := fonts(t, 1)
	k := Layout(Content{Accent: accent, Title: "saved", Bar: &Bar{}}, f, false)
	img := k.Draw(-1, true, 1)
	assert.Equal(t, accent, img.RGBAAt(cardWidth/2, k.Size.Y-1), "the strip is solid like the text")
	assert.Equal(t, accent, img.RGBAAt(cardWidth-2, k.Size.Y-2), "the strip covers the blocks of work with no known end")
}

func TestTheCountdownSitsAtTheBottomOfAnOpenCard(t *testing.T) {
	f := fonts(t, 1)
	open := Layout(Content{Accent: accent, Title: "saved", Body: "line\nline", Buttons: []Button{{"Ack", "ack"}}}, f, true)
	closed := Layout(Content{Accent: accent, Title: "saved", Body: "line\nline", Buttons: []Button{{"Ack", "ack"}}}, f, false)
	assert.Greater(t, open.Size.Y, closed.Size.Y)
	img := open.Draw(-1, false, 0.5)
	assert.Equal(t, accent, img.RGBAAt(1, open.Size.Y-1))
	assert.NotEqual(t, accent, img.RGBAAt(1, closed.Size.Y-1), "the strip follows the edge of the open card")
}

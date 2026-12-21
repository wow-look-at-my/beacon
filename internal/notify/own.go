// own.go holds BannerTime.

package notify

import (
	"image/color"
	"runtime"
	"strings"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/popup"
)

// BannerTime is how long the card of a banner, or of work that is over, stays up. A page, a question and work that runs stay until they end.
const BannerTime = 10 * time.Second

var ownAccent = map[alert.Severity]color.RGBA{
	alert.Page:   {0xd9, 0x2d, 0x20, 0xff},
	alert.Banner: {0xe8, 0x8a, 0x10, 0xff},
	alert.Badge:  {0x2f, 0x7d, 0xe1, 0xff},
	alert.Log:    {0x7a, 0x7a, 0x7a, 0xff},
}

// endedAccent is the color of work that is over, by its result. The empty result is work that gave none.
var endedAccent = map[string]color.RGBA{
	"":              {0x7a, 0x7a, 0x7a, 0xff},
	alert.Succeeded: {0x2e, 0xa0, 0x43, 0xff},
	alert.Failed:    {0xd9, 0x2d, 0x20, 0xff},
}

// ownNotifier shows alerts as cards that beacon draws itself.
type ownNotifier struct {
	d       *popup.Display
	actions chan Action
}

func newOwn() (Notifier, error) {
	d, err := popup.Open()
	if err != nil {
		return nil, err
	}
	n := &ownNotifier{d: d, actions: make(chan Action, 32)}
	go n.listen()
	return n, nil
}

func (n *ownNotifier) Describe() string {
	if runtime.GOOS == "darwin" {
		return "cards that beacon draws in its own panels"
	}
	return "cards that beacon draws on the X display"
}

func (n *ownNotifier) Actions() <-chan Action { return n.actions }

func (n *ownNotifier) listen() {
	for c := range n.d.Clicks() {
		switch c.Action {
		case popup.ActionClose:
			n.d.Hide(c.ID)
		case "":
			n.actions <- Action{AlertID: c.ID, Name: ActionDefault}
		default:
			n.actions <- Action{AlertID: c.ID, Name: c.Action}
		}
	}
}

// bodySep is what a sender puts between the parts of a body.
const bodySep = " · "

// timeLeft splits a body into the parts that say how much time is left and
// the other parts. Such a part ends in " left", as in "22m left".
func timeLeft(body string) (left []string, rest string) {
	var keep []string
	for _, part := range strings.Split(body, bodySep) {
		if strings.HasSuffix(part, " left") {
			left = append(left, part)
		} else {
			keep = append(keep, part)
		}
	}
	return left, strings.Join(keep, bodySep)
}

// cardFor turns an alert into the content of its card. A click on the card
// opens the link, so the card has no button for it.
func cardFor(a alert.Alert) popup.Content {
	c := popup.Content{Accent: ownAccent[a.Severity], Title: a.Title, Body: a.Body}
	if p := a.Progress; p != nil && p.Ended {
		// The color of work that is over says how it ended, not how loud the alert is.
		c.Accent = endedAccent[p.Result]
		c.Dim = p.Result != alert.Failed
	} else if p != nil {
		pct, known := p.Percent()
		c.Bar = &popup.Bar{Fraction: float64(pct) / 100, Known: known}
		// The title row of work that runs shows the time left, then how far it is.
		var note []string
		note, c.Body = timeLeft(a.Body)
		if known {
			note = append(note, p.String())
		}
		c.Note = strings.Join(note, bodySep)
	}
	for _, choice := range a.Choices {
		c.Buttons = append(c.Buttons, popup.Button{Label: choice, Action: ChoicePrefix + choice})
	}
	if len(a.Choices) == 0 && a.Progress == nil {
		c.Buttons = append(c.Buttons, popup.Button{Label: "Ack", Action: ActionAck})
	}
	return c
}

// cardTime is how long the card of an alert stays up. Zero: until it ends.
func cardTime(a alert.Alert) time.Duration {
	if a.Show > 0 {
		return a.Show
	}
	if a.Ended() {
		return BannerTime
	}
	if a.Severity >= alert.Page || len(a.Choices) > 0 || a.Progress != nil {
		return 0
	}
	return BannerTime
}

func (n *ownNotifier) Show(a alert.Alert) error {
	return n.d.Show(a.ID, cardFor(a), cardTime(a))
}

// Update redraws the card of an alert that changed. An alert with no card
// stays without one.
func (n *ownNotifier) Update(a alert.Alert) error {
	if !n.d.Has(a.ID) {
		return nil
	}
	return n.Show(a)
}

// SelfTimed reports whether the card of a ends on its own clock.
func (n *ownNotifier) SelfTimed(a alert.Alert) bool { return a.Show > 0 }

func (n *ownNotifier) Retract(alertID string) error {
	n.d.Hide(alertID)
	return nil
}

func (n *ownNotifier) Close() error { return n.d.Close() }

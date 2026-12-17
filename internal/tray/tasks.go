// tasks.go holds barCells.

package tray

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/wow-look-at-my/beacon/internal/alert"
)

// barCells is the width of the text bar in a menu line.
const barCells = 10

// stays reports whether the notification of a firing alert stays up until the
// alert ends. This is a page, and a question or work that the daemon popped.
func stays(a alert.Alert) bool {
	if a.Severity == alert.Page {
		return true
	}
	return a.Severity == alert.Banner && !a.NotifiedAt.IsZero() && (a.Runs() || len(a.Choices) > 0)
}

// bar draws the progress as text, for a menu that shows only a title.
func bar(p alert.Progress) string {
	pct, ok := p.Percent()
	switch {
	case p.Result == alert.Succeeded:
		return "✔"
	case p.Result == alert.Failed:
		return "✖"
	case p.Ended:
		return "■"
	case !ok:
		return "⏳"
	}
	full := pct * barCells / 100
	return strings.Repeat("▰", full) + strings.Repeat("▱", barCells-full) + " " + strconv.Itoa(pct) + "%"
}

// taskLabel is the icon label while only work runs: the percent of a single
// item, when the icon font can show it.
func taskLabel(tasks []alert.Alert) string {
	if len(tasks) != 1 {
		return ""
	}
	pct, ok := tasks[0].Progress.Percent()
	if !ok || pct > 99 {
		return ""
	}
	return strconv.Itoa(pct)
}

// taskItems lists the work, above the alerts. The caller puts the work that runs first.
func (t *Tray) taskItems(tasks []alert.Alert) []MenuItem {
	if len(tasks) == 0 {
		return nil
	}
	ctx := context.Background()
	items := []MenuItem{{Separator: true}}
	shown := tasks
	if len(shown) > MaxMenuAlerts {
		shown = shown[:MaxMenuAlerts]
	}
	for _, a := range shown {
		id := a.ID
		sub := []MenuItem{{Title: id, Disabled: true}, {Title: a.Progress.String(), Disabled: true}}
		if a.Body != "" {
			sub = append(sub, MenuItem{Title: trim(a.Body, 80), Disabled: true})
		}
		if a.URL != "" {
			url := a.URL
			sub = append(sub, MenuItem{Title: "Open link", OnClick: func() { t.do(func() error { return t.open(url) }, "open "+url) }})
		}
		sub = append(sub, MenuItem{Title: "Dismiss", OnClick: func() {
			t.do(func() error { _, err := t.c.Resolve(ctx, id); return err }, "resolve "+id)
		}})
		items = append(items, MenuItem{Title: bar(*a.Progress) + "  " + trim(a.Title, 50), Children: sub})
	}
	if extra := len(tasks) - len(shown); extra > 0 {
		items = append(items, MenuItem{Title: fmt.Sprintf("… and %d more (beacon list)", extra), Disabled: true})
	}
	return items
}

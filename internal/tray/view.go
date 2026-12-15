// view.go holds view.

package tray

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
)

// view is everything the icon and menu show. The UI updates only when it
// changes, so a steady state never redraws the icon.
type view struct {
	connected bool
	connErr   string
	paused    time.Time
	active    []alert.Alert
	tasks     []alert.Alert
	// ended is the work that is over. It changes no icon and no count.
	ended  []alert.Alert
	firing   int
	acked     int
	top       alert.Severity
}

func (t *Tray) view() view {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	v := view{connected: t.connected, connErr: t.connErr, top: -1}
	if now.Before(t.paused) {
		v.paused = t.paused
	}
	for _, a := range t.alerts {
		if !a.Active() || a.Severity == alert.Log {
			continue
		}
		if a.Ended() {
			v.ended = append(v.ended, a)
			continue
		}
		if a.Progress != nil {
			v.tasks = append(v.tasks, a)
			continue
		}
		v.active = append(v.active, a)
		if a.State == alert.Firing && !a.Silenced(now) {
			v.firing++
			if a.Severity > v.top {
				v.top = a.Severity
			}
		} else {
			v.acked++
		}
	}
	alert.Sort(v.active)
	alert.Sort(v.tasks)
	alert.Sort(v.ended)
	return v
}

func (v view) key() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%d|", v.connected, v.connErr, v.paused.Unix())
	for _, a := range v.active {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%d,%s,%q;", a.ID, a.State, a.Severity, a.Title, a.SilencedUntil.Unix(), a.URL, a.Choices)
	}
	for _, a := range slices.Concat(v.tasks, v.ended) {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%d;", a.ID, a.Title, a.Body, a.URL, *a.Progress)
	}
	return b.String()
}

func (v view) icon() IconSpec {
	switch {
	case !v.connected:
		return IconSpec{Fill: colorQuiet, Ring: true, Label: "!"}
	case v.firing > 0:
		fill := colorBadge
		switch v.top {
		case alert.Page:
			fill = colorPage
		case alert.Banner:
			fill = colorBanner
		}
		return IconSpec{Fill: fill, Label: countLabel(v.firing)}
	case len(v.tasks) > 0:
		return IconSpec{Fill: colorBadge, Ring: true, Label: taskLabel(v.tasks)}
	case v.acked > 0:
		return IconSpec{Fill: colorQuiet, Label: countLabel(v.acked)}
	}
	return IconSpec{Fill: colorClear, Ring: true}
}

func (v view) summary() string {
	var parts []string
	if v.firing > 0 {
		parts = append(parts, fmt.Sprintf("%d firing", v.firing))
	}
	if v.acked > 0 {
		parts = append(parts, fmt.Sprintf("%d acked or silenced", v.acked))
	}
	if n := len(v.tasks); n > 0 {
		parts = append(parts, fmt.Sprintf("%d in progress", n))
	}
	if len(parts) == 0 {
		return "All clear"
	}
	return strings.Join(parts, " · ")
}

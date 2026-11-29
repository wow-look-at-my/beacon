// systray.go holds systrayUI.

package tray

import (
	"context"
	"sync"

	"fyne.io/systray"
)

// systrayUI is the Linux backend: a StatusNotifierItem over D-Bus.
type systrayUI struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (u *systrayUI) SetIcon(png []byte) { systray.SetIcon(png) }

func (u *systrayUI) SetTooltip(text string) { systray.SetTooltip(text) }

// SetMenu rebuilds the whole menu. The goroutines that waited on the items
// end with it.
func (u *systrayUI) SetMenu(items []MenuItem) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cancel != nil {
		u.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.cancel = cancel
	systray.ResetMenu()
	for _, it := range items {
		if it.Separator {
			systray.AddSeparator()
			continue
		}
		add(ctx, systray.AddMenuItem(it.Title, ""), it)
	}
}

func add(ctx context.Context, m *systray.MenuItem, it MenuItem) {
	if it.Disabled {
		m.Disable()
	}
	for _, c := range it.Children {
		if c.Separator {
			m.AddSeparator()
			continue
		}
		add(ctx, m.AddSubMenuItem(c.Title, ""), c)
	}
	if it.OnClick == nil {
		return
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, open := <-m.ClickedCh:
				// A removed item's channel reads as ready. That is not a
				// click, so an old handler must never run for it.
				if !open || ctx.Err() != nil {
					return
				}
				go it.OnClick()
			}
		}
	}()
}

// runSystray shows the icon and blocks until quit runs.
func runSystray(start func(ui UI)) (err error) {
	setQuit(systray.Quit)
	ui := &systrayUI{}
	systray.Run(func() {
		systray.SetTitle("")
		go start(ui)
	}, nil)
	return nil
}

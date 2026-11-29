//go:build linux || (darwin && cgo)

// systray.go holds Supported.

package tray

import (
	"context"
	"sync"

	"fyne.io/systray"
)

// Supported reports whether this build can show a tray icon.
const Supported = true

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
			case <-m.ClickedCh:
				go it.OnClick()
			}
		}
	}()
}

// RunUI shows the tray icon and blocks until Quit. start runs once the
// icon exists.
func RunUI(start func(ui UI)) {
	ui := &systrayUI{}
	systray.Run(func() {
		systray.SetTitle("")
		go start(ui)
	}, nil)
}

// Quit removes the tray icon and makes RunUI return.
func Quit() { systray.Quit() }

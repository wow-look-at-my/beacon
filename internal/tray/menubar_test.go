package tray

import (
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

// TestMenuBarNative makes a real NSStatusItem on a macOS host, gives it an
// icon, a tooltip and a nested menu. It has AppKit perform a menu item's
// action on the main thread. The click must arrive at the Go handler.
func TestMenuBarNative(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the native menu bar needs a macOS host")
	}
	ready := make(chan UI, 1)
	stopped := make(chan error, 1)
	mainThread <- func() { stopped <- runMenuBar(func(ui UI) { ready <- ui }) }
	var bar *menuBar
	select {
	case ui := <-ready:
		bar = ui.(*menuBar)
	case err := <-stopped:
		require.NoError(t, err, "the menu bar stopped before it was ready")
	case <-time.After(60 * time.Second):
		t.Fatal("the menu bar never became ready")
	}

	bar.SetIcon(RenderIcon(IconSpec{Fill: colorPage, Label: "1"}))
	bar.SetTooltip("beacon: 1 firing")
	clicked := make(chan string, 4)
	bar.SetMenu([]MenuItem{
		{Title: "Ack", OnClick: func() { clicked <- "ack" }},
		{Title: "1 firing", Disabled: true},
		{Separator: true},
		{Title: "🔴 disk full", Children: []MenuItem{
			{Title: "Resolve", OnClick: func() { clicked <- "resolve" }},
		}},
	})

	objc.Pool(func() {
		assert.NotZero(t, objc.Send(bar.button, "image"), "the icon is set")
		assert.Equal(t, "beacon: 1 firing", objc.GoString(objc.Send(bar.button, "toolTip")))
		menu := objc.Send(bar.item, "menu")
		require.NotZero(t, menu)
		assert.Equal(t, uintptr(4), objc.Send(menu, "numberOfItems"))
		assert.Equal(t, "Ack", objc.GoString(objc.Send(objc.Send(menu, "itemAtIndex:", 0), "title")))
		parent := objc.Send(menu, "itemAtIndex:", 3)
		assert.Equal(t, "🔴 disk full", objc.GoString(objc.Send(parent, "title")))
		sub := objc.Send(parent, "submenu")
		require.NotZero(t, sub)
		assert.Equal(t, "Resolve", objc.GoString(objc.Send(objc.Send(sub, "itemAtIndex:", 0), "title")))
		assert.Zero(t, objc.Send(objc.Send(menu, "itemAtIndex:", 1), "isEnabled")&0xff, "a disabled entry is disabled")

		// The object argument is the item index: nil is the first index, "Ack".
		objc.OnMain(menu, "performActionForItemAtIndex:", 0)
	})
	select {
	case got := <-clicked:
		assert.Equal(t, "ack", got)
	case <-time.After(20 * time.Second):
		t.Fatal("the click did not reach its handler")
	}

	bar.SetMenu([]MenuItem{{Title: "All clear", Disabled: true}})
	objc.Pool(func() {
		assert.Equal(t, uintptr(1), objc.Send(objc.Send(bar.item, "menu"), "numberOfItems"), "a new menu replaces the old one")
	})
	select {
	case err := <-stopped:
		t.Fatalf("the event loop stopped: %v", err)
	default:
	}
}

func TestMenuBarUnavailableOffMac(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("this host has a menu bar")
	}
	_, err := newMenuBar()
	require.ErrorIs(t, err, objc.ErrUnavailable)
	require.ErrorIs(t, runMenuBar(func(UI) {}), objc.ErrUnavailable)
}

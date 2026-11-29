// menubar.go is the macOS backend: a native NSStatusItem, driven through the
// Objective-C runtime with no cgo and no helper process.

package tray

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/wow-look-at-my/tray-tool/internal/objc"
)

const (
	// nsVariableStatusItemLength lets the item size itself to its content.
	nsVariableStatusItemLength = -1.0
	// nsApplicationActivationPolicyAccessory keeps beacon out of the Dock.
	nsApplicationActivationPolicyAccessory = 1
	// menuBarIconPoints is the edge of the icon.
	menuBarIconPoints = 18.0
)

// menuBar is the native status item. The item and its button change only on
// the main thread, through objc.OnMain. Any goroutine may call the methods.
type menuBar struct {
	app    objc.ID
	bar    objc.ID
	item   objc.ID
	button objc.ID
	target objc.ID

	mu      sync.Mutex
	nextTag uintptr
	clicks  map[uintptr]func()
	menu    objc.ID
}

func (m *menuBar) SetIcon(png []byte) {
	objc.Pool(func() {
		data := objc.Data(png)
		defer objc.Release(data)
		img := objc.Send(objc.Send(objc.Class("NSImage"), "alloc"), "initWithData:", data)
		if img == 0 {
			slog.Error("the menu bar icon did not decode; the old icon stays", "bytes", len(png))
			return
		}
		defer objc.Release(img)
		objc.SendFloat(img, "setSize:", []float64{menuBarIconPoints, menuBarIconPoints})
		objc.OnMain(m.button, "setImage:", img)
	})
}

func (m *menuBar) SetTooltip(text string) {
	objc.Pool(func() {
		s := objc.String(text)
		defer objc.Release(s)
		objc.OnMain(m.button, "setToolTip:", s)
	})
}

// SetMenu builds a new NSMenu and hands it to the item on the main thread.
// Each clickable entry gets a fresh tag, so a click on a menu that was since
// replaced finds no handler.
func (m *menuBar) SetMenu(items []MenuItem) {
	objc.Pool(func() {
		m.mu.Lock()
		clicks := map[uintptr]func(){}
		menu := m.build(items, clicks)
		m.clicks = clicks
		old := m.menu
		m.menu = menu
		m.mu.Unlock()
		objc.OnMain(m.item, "setMenu:", menu)
		objc.Release(old)
	})
}

func (m *menuBar) build(items []MenuItem, clicks map[uintptr]func()) objc.ID {
	menu := objc.Send(objc.Send(objc.Class("NSMenu"), "alloc"), "init")
	objc.Send(menu, "setAutoenablesItems:", 0)
	empty := objc.String("")
	defer objc.Release(empty)
	for _, it := range items {
		if it.Separator {
			objc.Send(menu, "addItem:", objc.Send(objc.Class("NSMenuItem"), "separatorItem"))
			continue
		}
		title := objc.String(it.Title)
		mi := objc.Send(objc.Send(objc.Class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:", title, objc.Sel(objc.ActionSelector), empty)
		objc.Release(title)
		enabled := uintptr(1)
		if it.Disabled {
			enabled = 0
		}
		objc.Send(mi, "setEnabled:", enabled)
		if it.OnClick != nil {
			m.nextTag++
			clicks[m.nextTag] = it.OnClick
			objc.Send(mi, "setTarget:", m.target)
			objc.Send(mi, "setTag:", m.nextTag)
		}
		if len(it.Children) > 0 {
			sub := m.build(it.Children, clicks)
			objc.Send(mi, "setSubmenu:", sub)
			objc.Release(sub)
		}
		objc.Send(menu, "addItem:", mi)
		objc.Release(mi)
	}
	return menu
}

func (m *menuBar) dispatch(tags <-chan uintptr) {
	for tag := range tags {
		m.mu.Lock()
		f := m.clicks[tag]
		m.mu.Unlock()
		if f != nil {
			go f()
		}
	}
}

// newMenuBar makes the status item. It must run on the main thread.
func newMenuBar() (*menuBar, error) {
	if err := objc.Load(); err != nil {
		return nil, err
	}
	if objc.Send(objc.Class("NSThread"), "isMainThread")&0xff == 0 {
		return nil, errors.New("the macOS menu bar must start on the main thread")
	}
	target, tags, err := objc.ActionTarget()
	if err != nil {
		return nil, err
	}
	m := &menuBar{target: target, clicks: map[uintptr]func(){}}
	var failed string
	objc.Pool(func() {
		m.app = objc.Send(objc.Class("NSApplication"), "sharedApplication")
		if m.app == 0 {
			failed = "NSApplication"
			return
		}
		objc.Send(m.app, "setActivationPolicy:", nsApplicationActivationPolicyAccessory)
		m.bar = objc.Send(objc.Class("NSStatusBar"), "systemStatusBar")
		m.item = objc.SendFloat(m.bar, "statusItemWithLength:", []float64{nsVariableStatusItemLength})
		if m.item == 0 {
			failed = "NSStatusItem"
			return
		}
		objc.Send(m.item, "retain")
		m.button = objc.Send(m.item, "button")
		if m.button == 0 {
			failed = "the status item button"
		}
	})
	if failed != "" {
		return nil, fmt.Errorf("the macOS menu bar cannot make %s", failed)
	}
	go m.dispatch(tags)
	return m, nil
}

// runMenuBar shows the item and runs the AppKit event loop on the calling
// thread, which must be the main thread. The loop ends only with the
// process, so quit removes the item and exits.
func runMenuBar(start func(ui UI)) error {
	m, err := newMenuBar()
	if err != nil {
		return err
	}
	setQuit(func() {
		objc.Pool(func() { objc.OnMain(m.bar, "removeStatusItem:", m.item) })
		os.Exit(0)
	})
	go start(m)
	if err := objc.SendLoop(m.app, "run"); err != nil {
		return err
	}
	return errors.New("the AppKit event loop stopped")
}

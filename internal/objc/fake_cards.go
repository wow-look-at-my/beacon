// fake_cards.go is the part of the in-memory runtime that the card windows
// use: the screen, the pointer, panels, and CoreGraphics bitmaps.

package objc

import (
	"math"
	"unsafe"
)

// fakeRowPad is the bytes that a fake bitmap adds to each row. CoreGraphics can add some too.
const fakeRowPad = 16

// SetScreen sets the frame of the first screen, the part that the menu bar
// and the Dock leave free, and the pixels in one point.
func (f *FakeHost) SetScreen(frame, visible [4]float64, backing float64) {
	f.mu.Lock()
	f.screen, f.visible, f.backing = frame, visible, backing
	f.mu.Unlock()
}

// SetPointer puts the pointer at a point of the screen, with Ctrl down or up.
func (f *FakeHost) SetPointer(x, y float64, ctrl bool) {
	f.mu.Lock()
	f.mouse, f.flags = [2]float64{x, y}, 0
	if ctrl {
		f.flags = ModifierControl
	}
	f.mu.Unlock()
}

// Image returns the width of a fake CGImage and its RGBA pixels with no bytes between the rows.
func (f *FakeHost) Image(img uintptr) (wide int, pix []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.objs[img]
	if o == nil {
		return 0, nil
	}
	return o.wide, append([]byte(nil), o.pix...)
}

// graphics answers a CoreGraphics call. The caller holds the lock.
func (f *FakeHost) graphics(name string, ints *[8]uintptr) uintptr {
	if name == "CGColorSpaceCreateWithName" {
		return f.object("CGColorSpace")
	}
	if name == "CGBitmapContextCreate" {
		ctx := f.object("CGContext")
		o := f.objs[ctx]
		o.wide, o.stride = int(ints[1]), int(ints[1])*4+fakeRowPad
		o.pix = make([]byte, o.stride*int(ints[2]))
		return ctx
	}
	o := f.objs[ints[0]]
	if o == nil || len(o.pix) == 0 {
		return 0
	}
	switch name {
	case "CGBitmapContextGetData":
		return uintptr(unsafe.Pointer(&o.pix[0]))
	case "CGBitmapContextGetBytesPerRow":
		return uintptr(o.stride)
	case "CGBitmapContextCreateImage":
		img := f.object("CGImage")
		i := f.objs[img]
		i.wide, i.stride = o.wide, o.wide*4
		for row := 0; row+o.stride <= len(o.pix); row += o.stride {
			i.pix = append(i.pix, o.pix[row:row+i.stride]...)
		}
		return img
	}
	return 0
}

// window runs a method of the screen, the pointer, a panel or a card view.
// It reports false for a method that is none of those. The caller holds the lock.
func (f *FakeHost) window(o *fakeObject, self uintptr, sel string, args []uintptr, floats *[4]float64) (uintptr, bool) {
	if _, mouse := cardSelectors[sel]; mouse && o.class == "BeaconCardView" {
		// What cardMouseStub does on a Mac.
		if ev := f.objs[args[0]]; ev != nil {
			writeWords(stubCardFD, f.sels[sel], self, uintptr(math.Float64bits(ev.rect[0])), uintptr(math.Float64bits(ev.rect[1])))
		}
		return 0, true
	}
	switch sel {
	case "screens":
		arr := f.object("NSArray")
		f.objs[arr].items = []uintptr{f.single("NSScreen.first", "NSScreen")}
		return arr, true
	case "objectAtIndex:":
		if int(args[0]) >= len(o.items) {
			return 0, true
		}
		return o.items[args[0]], true
	case "frame":
		*floats = o.rect
		if o.class == "NSScreen" {
			*floats = f.screen
		}
	case "visibleFrame":
		*floats = f.visible
	case "backingScaleFactor":
		floats[0] = f.backing
	case "mouseLocation":
		floats[0], floats[1] = f.mouse[0], f.mouse[1]
	case "modifierFlags":
		return f.flags, true
	case "initWithContentRect:styleMask:backing:defer:":
		o.rect, o.props["styleMask"] = *floats, args[0]
		return self, true
	case "initWithFrame:", "initWithRect:options:owner:userInfo:":
		o.rect = *floats
		return self, true
	case "initWithCGImage:size:":
		o.props["cgImage"] = args[0]
		return self, true
	case "setFrame:display:":
		o.rect = *floats
	case "orderFrontRegardless":
		f.fronts++
		o.props["visible"], o.props["front"] = 1, f.fronts
	case "orderOut:", "close":
		o.props["visible"] = 0
	case "isVisible":
		return o.props["visible"], true
	case "clearColor":
		return f.single("NSColor.clear", "NSColor"), true
	case "mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:":
		ev := f.object("NSEvent")
		f.objs[ev].rect = *floats
		return ev, true
	default:
		return 0, false
	}
	return 0, true
}

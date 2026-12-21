// fake.go is an in-memory Objective-C runtime for tests. It keeps enough of
// AppKit's behavior for the code above the bridge to run on a machine that is
// not a Mac.

package objc

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

type fakeObject struct {
	class string
	props map[string]uintptr
	items []uintptr
	str   string
	size  uintptr
	num   int64
	// rect is the frame of a window or a view, or the place of a mouse event.
	rect [4]float64
	// pix is the pixels of a bitmap context or of an image, stride bytes a row.
	pix          []byte
	wide, stride int
}

// FakeHost is a Host that answers the calls the bridge makes. A setter
// stores a property, a getter reads it, and the methods that beacon relies
// on behave as AppKit's do. A click or a delivery writes to the same pipes
// that the assembly stubs write to on a Mac.
type FakeHost struct {
	mu       sync.Mutex
	next     uintptr
	objs     map[uintptr]*fakeObject
	classes  map[string]uintptr
	sels     map[string]uintptr
	selNames map[uintptr]string
	syms     map[string]uintptr
	symNames map[uintptr]string
	singles  map[string]uintptr
	keep     [][]byte
	swizzled bool
	confirm  bool

	globals map[string]*uintptr
	offMain bool
	// The screen in points, from its bottom left corner, and the pixels in one point.
	screen, visible [4]float64
	backing         float64
	// The pointer in the points of the screen, and the keys that are down.
	mouse [2]float64
	flags uintptr
	// fronts counts the windows that came to the front.
	fronts uintptr
}

const fakeRowPad = 16

const (
	fakeDlopen = iota + 1
	fakeDlsym
	fakeDlerror
)

// NewFakeHost makes a fake host that confirms each notification.
func NewFakeHost() *FakeHost {
	return &FakeHost{
		next:     0x1000,
		objs:     map[uintptr]*fakeObject{},
		classes:  map[string]uintptr{},
		sels:     map[string]uintptr{},
		selNames: map[uintptr]string{},
		syms:     map[string]uintptr{},
		symNames: map[uintptr]string{},
		singles:  map[string]uintptr{},
		confirm:  true,
		globals:  map[string]*uintptr{},
		screen:   [4]float64{0, 0, 1440, 900},
		visible:  [4]float64{0, 70, 1440, 805},
		backing:  2,
	}
}

// SetMainThread chooses whether the caller counts as the main thread. Off it, MainSend goes through the main queue.
func (f *FakeHost) SetMainThread(on bool) {
	f.mu.Lock()
	f.offMain = !on
	f.mu.Unlock()
}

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

func (f *FakeHost) Image(img uintptr) (wide int, pix []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.objs[img]
	if o == nil {
		return 0, nil
	}
	return o.wide, append([]byte(nil), o.pix...)
}

// SetConfirm chooses whether a delivered notification is reported to the
// delegate. A Mac that refuses notifications reports nothing.
func (f *FakeHost) SetConfirm(on bool) {
	f.mu.Lock()
	f.confirm = on
	f.mu.Unlock()
}

func (f *FakeHost) DL() (dlopen, dlsym, dlerror uintptr, ok bool) {
	return fakeDlopen, fakeDlsym, fakeDlerror, true
}

func (f *FakeHost) Darwin() bool { return true }

func (f *FakeHost) id() uintptr {
	f.next += 0x10
	return f.next
}

func (f *FakeHost) object(class string) uintptr {
	id := f.id()
	f.objs[id] = &fakeObject{class: class, props: map[string]uintptr{}}
	return id
}

func (f *FakeHost) intern(table map[string]uintptr, names map[uintptr]string, name string) uintptr {
	if id, ok := table[name]; ok {
		return id
	}
	id := f.id()
	table[name] = id
	if names != nil {
		names[id] = name
	}
	return id
}

func (f *FakeHost) classOf(name string) uintptr {
	if id, ok := f.classes[name]; ok {
		return id
	}
	id := f.object("Class")
	f.objs[id].str = name
	f.classes[name] = id
	return id
}

func (f *FakeHost) single(key, class string) uintptr {
	if id, ok := f.singles[key]; ok {
		return id
	}
	id := f.object(class)
	f.singles[key] = id
	return id
}

func (f *FakeHost) text(s string) uintptr {
	id := f.object("NSString")
	f.objs[id].str = s
	return id
}

func bytesAt(p, n uintptr) []byte {
	if p == 0 || n == 0 {
		return nil
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	return append([]byte(nil), unsafe.Slice((*byte)(base), n)...)
}

func hashOf(s string) uintptr {
	h := fnv.New64a()
	h.Write([]byte(s))
	return uintptr(h.Sum64())
}

func writeWords(fd uintptr, words ...uintptr) {
	buf := make([]byte, 8*len(words))
	for i, w := range words {
		binary.LittleEndian.PutUint64(buf[8*i:], uint64(w))
	}
	_, _ = syscall.Write(int(fd), buf)
}

// Call answers one C call of the bridge.
func (f *FakeHost) Call(fnID uintptr, ints *[8]uintptr, floats *[4]float64, _ uintptr) uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call(fnID, ints, floats)
}

// call answers one C call. The caller holds the lock.
func (f *FakeHost) call(fnID uintptr, ints *[8]uintptr, floats *[4]float64) uintptr {
	switch fnID {
	case fakeDlopen:
		return 1
	case fakeDlsym:
		name := goString(ints[1])
		if strings.HasPrefix(name, "kCG") {
			// A constant is a word that holds an object.
			if f.globals[name] == nil {
				w := f.text(name)
				f.globals[name] = &w
			}
			return uintptr(unsafe.Pointer(f.globals[name]))
		}
		return f.intern(f.syms, f.symNames, name)
	case fakeDlerror:
		return 0
	}
	switch f.symNames[fnID] {
	case "dispatch_sync_f":
		// What mainCallStub does on a Mac: run the ccall and store its results.
		c := (*ccall)(hostPointer(ints[1]))
		iv := c.ints
		var fv [4]float64
		copy(fv[:], c.floats[:4])
		c.ret = f.call(c.fn, &iv, &fv)
		copy(c.floats[4:], fv[:])
		return 0
	case "CGColorSpaceCreateWithName":
		return f.object("CGColorSpace")
	case "CGBitmapContextCreate":
		ctx := f.object("CGContext")
		o := f.objs[ctx]
		o.wide, o.stride = int(ints[1]), int(ints[1])*4+fakeRowPad
		o.pix = make([]byte, o.stride*int(ints[2]))
		return ctx
	case "CGBitmapContextGetData":
		if o := f.objs[ints[0]]; o != nil && len(o.pix) > 0 {
			return uintptr(unsafe.Pointer(&o.pix[0]))
		}
		return 0
	case "CGBitmapContextGetBytesPerRow":
		if o := f.objs[ints[0]]; o != nil {
			return uintptr(o.stride)
		}
		return 0
	case "CGBitmapContextCreateImage":
		o := f.objs[ints[0]]
		if o == nil {
			return 0
		}
		img := f.object("CGImage")
		i := f.objs[img]
		i.wide, i.stride = o.wide, o.wide*4
		for row := 0; row+o.stride <= len(o.pix); row += o.stride {
			i.pix = append(i.pix, o.pix[row:row+i.stride]...)
		}
		return img
	case "objc_getClass":
		return f.classOf(goString(ints[0]))
	case "sel_registerName":
		return f.intern(f.sels, f.selNames, goString(ints[0]))
	case "objc_allocateClassPair":
		return f.classOf(goString(ints[1]))
	case "class_addMethod", "objc_autoreleasePoolPush", "class_getInstanceMethod", "method_getImplementation":
		return 1
	case "method_setImplementation":
		f.swizzled = true
		return 1
	case "objc_msgSend":
		sel := f.selNames[ints[1]]
		if sel == "run" {
			// The AppKit loop never returns.
			f.mu.Unlock()
			select {}
		}
		return f.send(ints[0], sel, ints[2:], floats)
	}
	return 0
}

// send runs one method. The caller holds the lock.
func (f *FakeHost) send(self uintptr, sel string, args []uintptr, floats *[4]float64) uintptr {
	o := f.objs[self]
	if o == nil {
		return 0
	}
	switch sel {
	case "alloc":
		return f.object(o.str)
	case "init", "retain":
		return self
	case "release", "setSize:", "removeStatusItem:":
		return 0
	case "isMainThread":
		if f.offMain {
			return 0
		}
		return 1
	case "screens":
		arr := f.object("NSArray")
		f.objs[arr].items = []uintptr{f.single("NSScreen.first", "NSScreen")}
		return arr
	case "objectAtIndex:":
		if int(args[0]) >= len(o.items) {
			return 0
		}
		return o.items[args[0]]
	case "frame":
		*floats = o.rect
		if o.class == "NSScreen" {
			*floats = f.screen
		}
		return 0
	case "visibleFrame":
		*floats = f.visible
		return 0
	case "backingScaleFactor":
		floats[0] = f.backing
		return 0
	case "mouseLocation":
		floats[0], floats[1] = f.mouse[0], f.mouse[1]
		return 0
	case "modifierFlags":
		return f.flags
	case "initWithContentRect:styleMask:backing:defer:":
		o.rect, o.props["styleMask"] = *floats, args[0]
		return self
	case "initWithFrame:", "initWithRect:options:owner:userInfo:":
		o.rect = *floats
		return self
	case "setFrame:display:":
		o.rect = *floats
		return 0
	case "orderFrontRegardless":
		f.fronts++
		o.props["visible"], o.props["front"] = 1, f.fronts
		return 0
	case "orderOut:", "close":
		o.props["visible"] = 0
		return 0
	case "isVisible":
		return o.props["visible"]
	case "clearColor":
		return f.single("NSColor.clear", "NSColor")
	case "mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:":
		ev := f.object("NSEvent")
		f.objs[ev].rect = *floats
		return ev
	case "initWithBytes:length:encoding:":
		o.str = string(bytesAt(args[0], args[1]))
		return self
	case "initWithBytes:length:":
		o.size = args[1]
		return self
	case "UTF8String":
		b := append([]byte(o.str), 0)
		f.keep = append(f.keep, b)
		return uintptr(unsafe.Pointer(&b[0]))
	case "length":
		if o.class == "NSData" {
			return o.size
		}
		return uintptr(utf8.RuneCountInString(o.str))
	case "hash":
		return hashOf(o.str)
	case "numberWithLongLong:":
		n := f.object("NSNumber")
		f.objs[n].num = int64(args[0])
		return n
	case "numberWithDouble:":
		n := f.object("NSNumber")
		f.objs[n].num, f.objs[n].rect[0] = int64(floats[0]), floats[0]
		return n
	case "doubleValue":
		floats[0] = o.rect[0]
		return 0
	case "longLongValue":
		return uintptr(o.num)
	case "sharedApplication", "systemStatusBar", "mainBundle", "defaultUserNotificationCenter":
		return f.single(o.str+"."+sel, o.str)
	case "bundleForClass:":
		return f.single("NSBundle.other", "NSBundle")
	case "bundleIdentifier":
		if f.swizzled && self == f.singles["NSBundle.mainBundle"] {
			return stubBundleID
		}
		return f.text("com.example.framework")
	case "separatorItem":
		return f.object("NSMenuItem")
	case "statusItemWithLength:":
		item := f.object("NSStatusItem")
		f.objs[item].props["button"] = f.object("NSStatusBarButton")
		return item
	case "initWithTitle:action:keyEquivalent:":
		o.props["title"], o.props["action"], o.props["enabled"] = args[0], args[1], 1
		return self
	case "initWithCGImage:size:":
		o.props["cgImage"] = args[0]
		return self
	case "initWithData:":
		o.props["data"] = args[0]
		return self
	case "addItem:":
		o.items = append(o.items, args[0])
		return 0
	case "numberOfItems", "count":
		return uintptr(len(o.items))
	case "itemAtIndex:":
		if int(args[0]) >= len(o.items) {
			return 0
		}
		return o.items[args[0]]
	case "performSelectorOnMainThread:withObject:waitUntilDone:", "performSelector:withObject:":
		return f.send(self, f.selNames[args[0]], args[1:2], floats)
	case "performActionForItemAtIndex:":
		if int(args[0]) >= len(o.items) {
			return 0
		}
		item := o.items[args[0]]
		it := f.objs[item]
		if it.props["enabled"] != 0 && it.props["target"] != 0 {
			f.send(it.props["target"], f.selNames[it.props["action"]], []uintptr{item}, floats)
		}
		return 0
	case ActionSelector:
		// What actionStub does on a Mac.
		if sender := f.objs[args[0]]; sender != nil {
			writeWords(stubFD, sender.props["tag"])
		}
		return 0
	case "deliverNotification:":
		o.items = append(o.items, args[0])
		if f.confirm && o.props["delegate"] != 0 {
			// What noteDeliveredStub does on a Mac.
			writeWords(stubNoteFD, NoteDelivered, hashOf(f.identifier(args[0])))
		}
		return 0
	case "removeDeliveredNotification:":
		kept := o.items[:0]
		for _, n := range o.items {
			if n != args[0] {
				kept = append(kept, n)
			}
		}
		o.items = kept
		return 0
	case "deliveredNotifications":
		arr := f.object("NSArray")
		f.objs[arr].items = append([]uintptr(nil), o.items...)
		return arr
	}
	if _, mouse := cardSelectors[sel]; mouse && o.class == "BeaconCardView" {
		// What cardMouseStub does on a Mac.
		if ev := f.objs[args[0]]; ev != nil {
			writeWords(stubCardFD, f.sels[sel], self, uintptr(math.Float64bits(ev.rect[0])), uintptr(math.Float64bits(ev.rect[1])))
		}
		return 0
	}
	if name, ok := strings.CutPrefix(sel, "set"); ok && strings.Count(sel, ":") == 1 {
		r, size := utf8.DecodeRuneInString(name)
		o.props[string(unicode.ToLower(r))+strings.TrimSuffix(name[size:], ":")] = args[0]
		return 0
	}
	if sel == "isEnabled" {
		return o.props["enabled"]
	}
	return o.props[sel]
}

func (f *FakeHost) identifier(note uintptr) string {
	n := f.objs[note]
	if n == nil {
		return ""
	}
	if s := f.objs[n.props["identifier"]]; s != nil {
		return s.str
	}
	return ""
}

// Delivered returns the identifiers of the notifications that the fake
// notification center holds.
func (f *FakeHost) Delivered() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	center := f.objs[f.singles["NSUserNotificationCenter.defaultUserNotificationCenter"]]
	if center == nil {
		return nil
	}
	var out []string
	for _, n := range center.items {
		out = append(out, f.identifier(n))
	}
	return out
}

// ClickNotification reports a click on the notification with the given
// identifier, as noteActivatedStub does on a Mac.
func (f *FakeHost) ClickNotification(identifier string, kind uintptr) {
	writeWords(stubNoteFD, kind, hashOf(identifier))
}

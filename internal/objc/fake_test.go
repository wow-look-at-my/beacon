package objc

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDriver calls a FakeHost of its own, as the bridge calls a host. It
// does not touch the host of the package, so it runs on a Mac too.
type fakeDriver struct {
	f       *FakeHost
	msgSend uintptr
}

func newFakeDriver() *fakeDriver {
	d := &fakeDriver{f: NewFakeHost()}
	d.msgSend = d.sym("objc_msgSend")
	return d
}

func (d *fakeDriver) call(fn uintptr, args ...uintptr) uintptr {
	var iv [8]uintptr
	var fv [4]float64
	copy(iv[:], args)
	return d.f.Call(fn, &iv, &fv, 0)
}

// named calls fn with one C string after the leading arguments.
func (d *fakeDriver) named(fn uintptr, name string, lead ...uintptr) uintptr {
	var p runtime.Pinner
	defer p.Unpin()
	return d.call(fn, append(lead, cstring(&p, name))...)
}

func (d *fakeDriver) sym(name string) uintptr   { return d.named(fakeDlsym, name, 0) }
func (d *fakeDriver) class(name string) uintptr { return d.named(d.sym("objc_getClass"), name) }
func (d *fakeDriver) sel(name string) uintptr   { return d.named(d.sym("sel_registerName"), name) }

func (d *fakeDriver) send(obj uintptr, sel string, args ...uintptr) uintptr {
	return d.call(d.msgSend, append([]uintptr{obj, d.sel(sel)}, args...)...)
}

func (d *fakeDriver) make(class string) uintptr {
	return d.send(d.send(d.class(class), "alloc"), "init")
}

func (d *fakeDriver) text(s string) uintptr {
	b := []byte(s)
	var p runtime.Pinner
	defer p.Unpin()
	p.Pin(&b[0])
	return d.send(d.send(d.class("NSString"), "alloc"), "initWithBytes:length:encoding:", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), utf8Encoding)
}

func TestFakeHostLoader(t *testing.T) {
	d := newFakeDriver()
	_, _, _, ok := d.f.DL()
	assert.True(t, ok)
	assert.True(t, d.f.Darwin())
	assert.EqualValues(t, 1, d.call(fakeDlopen))
	assert.Zero(t, d.call(fakeDlerror))
	assert.Equal(t, d.sym("write"), d.sym("write"), "a symbol keeps its address")
	assert.Zero(t, d.call(d.sym("write")), "a function the fake does not know returns zero")
	assert.Zero(t, d.send(0xdead, "length"), "a message to an unknown object returns zero")
	assert.EqualValues(t, 1, d.named(d.sym("class_addMethod"), "v@:@"))
	assert.Equal(t, d.class("BeaconThing"), d.named(d.sym("objc_allocateClassPair"), "BeaconThing", 0))
}

func TestFakeHostValues(t *testing.T) {
	d := newFakeDriver()
	s := d.text("héllo")
	assert.Equal(t, "héllo", goString(d.send(s, "UTF8String")))
	assert.EqualValues(t, 5, d.send(s, "length"), "the length counts characters")
	assert.Equal(t, hashOf("héllo"), d.send(s, "hash"))
	assert.Equal(t, s, d.send(s, "retain"))
	assert.Zero(t, d.send(s, "release"))

	raw := []byte{1, 2, 3}
	var p runtime.Pinner
	p.Pin(&raw[0])
	data := d.send(d.send(d.class("NSData"), "alloc"), "initWithBytes:length:", uintptr(unsafe.Pointer(&raw[0])), 3)
	p.Unpin()
	assert.EqualValues(t, 3, d.send(data, "length"))

	n := d.send(d.class("NSNumber"), "numberWithLongLong:", 42)
	assert.EqualValues(t, 42, d.send(n, "longLongValue"))
	iv := [8]uintptr{d.class("NSNumber"), d.sel("numberWithDouble:")}
	fv := [4]float64{7.9}
	assert.EqualValues(t, 7, d.send(d.f.Call(d.msgSend, &iv, &fv, 0), "longLongValue"))
}

func TestFakeHostBundles(t *testing.T) {
	d := newFakeDriver()
	app := d.send(d.class("NSApplication"), "sharedApplication")
	assert.Equal(t, app, d.send(d.class("NSApplication"), "sharedApplication"), "one application")
	assert.EqualValues(t, 1, d.send(app, "isMainThread"))

	main := d.send(d.class("NSBundle"), "mainBundle")
	other := d.send(d.class("NSBundle"), "bundleForClass:", d.class("NSString"))
	assert.NotEqual(t, main, other)
	assert.Equal(t, "com.example.framework", goString(d.send(d.send(main, "bundleIdentifier"), "UTF8String")))
	assert.EqualValues(t, 1, d.call(d.sym("method_setImplementation")))
	assert.Equal(t, stubBundleID, d.send(main, "bundleIdentifier"), "the main bundle answers with the identity after the change")
	assert.Equal(t, "com.example.framework", goString(d.send(d.send(other, "bundleIdentifier"), "UTF8String")))
}

func TestFakeHostMenu(t *testing.T) {
	d := newFakeDriver()
	menu := d.make("NSMenu")
	title := d.text("Ack")
	item := d.send(d.send(d.class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:", title, d.sel("go:"), 0)
	d.send(item, "setTag:", 7)
	assert.EqualValues(t, 7, d.send(item, "tag"))
	assert.Equal(t, title, d.send(item, "title"))
	assert.EqualValues(t, 1, d.send(item, "isEnabled"))

	d.send(menu, "addItem:", item)
	d.send(menu, "addItem:", d.send(d.class("NSMenuItem"), "separatorItem"))
	assert.EqualValues(t, 2, d.send(menu, "numberOfItems"))
	assert.Equal(t, item, d.send(menu, "itemAtIndex:", 0))
	assert.Zero(t, d.send(menu, "itemAtIndex:", 9))

	// An item with no target does nothing, and neither does an index past the end.
	assert.Zero(t, d.send(menu, "performActionForItemAtIndex:", 0))
	assert.Zero(t, d.send(menu, "performActionForItemAtIndex:", 9))

	d.send(item, "performSelector:withObject:", d.sel("setTitle:"), d.text("Done"))
	assert.Equal(t, "Done", goString(d.send(d.send(item, "title"), "UTF8String")), "a performed selector runs the method")

	bar := d.send(d.class("NSStatusBar"), "systemStatusBar")
	status := d.send(bar, "statusItemWithLength:")
	assert.NotZero(t, d.send(status, "button"))
	image := d.send(d.send(d.class("NSImage"), "alloc"), "initWithData:", 0x55)
	assert.EqualValues(t, 0x55, d.send(image, "data"))
	assert.Zero(t, d.send(bar, "removeStatusItem:", status))
}

func TestFakeHostNotificationCenter(t *testing.T) {
	d := newFakeDriver()
	center := d.send(d.class("NSUserNotificationCenter"), "defaultUserNotificationCenter")
	require.NotZero(t, center)
	assert.Empty(t, d.f.Delivered())

	note := d.make("NSUserNotification")
	d.send(note, "setIdentifier:", d.text("disk/full"))
	d.f.SetConfirm(false)
	d.send(center, "deliverNotification:", note)
	d.send(center, "deliverNotification:", d.make("NSUserNotification"))
	assert.Equal(t, []string{"disk/full", ""}, d.f.Delivered())
	assert.EqualValues(t, 2, d.send(d.send(center, "deliveredNotifications"), "count"))

	d.send(center, "performSelectorOnMainThread:withObject:waitUntilDone:", d.sel("removeDeliveredNotification:"), note, 1)
	assert.Equal(t, []string{""}, d.f.Delivered())
	assert.Empty(t, NewFakeHost().Delivered(), "a host with no center holds nothing")
	assert.Empty(t, d.f.identifier(0xdead))
}

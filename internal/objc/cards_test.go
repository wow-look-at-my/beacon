package objc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFloatResults(t *testing.T) {
	needMac(t)
	Pool(func() {
		n := SendFloat(Class("NSNumber"), "numberWithDouble:", []float64{-2.75})
		_, got := SendRet(n, "doubleValue", nil)
		assert.InDelta(t, -2.75, got[0], 0, "a float result comes back from its register")
	})
}

func TestGlobalsAndSymbols(t *testing.T) {
	needMac(t)
	srgb, err := Global("kCGColorSpaceSRGB")
	require.NoError(t, err)
	assert.NotZero(t, srgb, "the constant holds a string")
	again, err := Global("kCGColorSpaceSRGB")
	require.NoError(t, err)
	assert.Equal(t, srgb, again)
	require.NoError(t, Has("CGBitmapContextCreate"))
	if fake == nil {
		require.Error(t, Has("beacon_no_such_function"), "a function that the host does not have is an error")
	}
}

// TestBitmapRoundTrip writes pixels into host memory and reads them back.
func TestBitmapRoundTrip(t *testing.T) {
	needMac(t)
	srgb, err := Global("kCGColorSpaceSRGB")
	require.NoError(t, err)
	space, err := CCall("CGColorSpaceCreateWithName", srgb)
	require.NoError(t, err)
	require.NotZero(t, space)
	const wide, high = 3, 2
	ctx, err := CCall("CGBitmapContextCreate", 0, wide, high, 8, 0, space, 1)
	require.NoError(t, err)
	require.NotZero(t, ctx, "CoreGraphics makes a bitmap of premultiplied RGBA")
	stride, _ := CCall("CGBitmapContextGetBytesPerRow", ctx)
	require.GreaterOrEqual(t, int(stride), wide*4)
	data, _ := CCall("CGBitmapContextGetData", ctx)
	require.NotZero(t, data)
	mem := Bytes(data, int(stride)*high)
	for i := range mem {
		mem[i] = byte(i)
	}
	assert.Equal(t, byte(int(stride)+1), Bytes(data+stride+1, 1)[0], "the bytes are the memory of the bitmap")
	img, _ := CCall("CGBitmapContextCreateImage", ctx)
	assert.NotZero(t, img)
	if fake != nil {
		w, pix := fake.Image(img)
		assert.Equal(t, wide, w)
		assert.Len(t, pix, wide*high*4, "an image has no bytes between its rows")
		assert.Equal(t, mem[int(stride):int(stride)+wide*4], pix[wide*4:], "the second row follows the first")
		w, pix = fake.Image(0xdead)
		assert.Zero(t, w)
		assert.Nil(t, pix)
	}
	_, _ = CCall("CGImageRelease", img)
	_, _ = CCall("CGContextRelease", ctx)
}

func TestMainSendOnTheFake(t *testing.T) {
	if fake == nil {
		t.Skip("this test binary runs no AppKit loop on a Mac; the popup tests send through the real main queue")
	}
	require.NoError(t, MainReady())
	for _, onMain := range []bool{true, false} {
		fake.SetMainThread(onMain)
		panel, _ := MainSend(Send(Class("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:", []float64{1, 2, 30, 40}, 128, 2, 0)
		require.NotZero(t, panel)
		ret, frame := MainSend(panel, "frame", nil)
		assert.Zero(t, ret)
		assert.Equal(t, [4]float64{1, 2, 30, 40}, frame, "the integer and float arguments and the float results cross to the main thread")
		MainSend(panel, "setFrame:display:", []float64{5, 6, 7, 8}, 1)
		_, frame = MainSend(panel, "frame", nil)
		assert.Equal(t, [4]float64{5, 6, 7, 8}, frame)
		MainSend(panel, "orderFrontRegardless", nil)
		visible, _ := MainSend(panel, "isVisible", nil)
		assert.EqualValues(t, 1, visible)
		MainSend(panel, "orderOut:", nil, 0)
		visible, _ = MainSend(panel, "isVisible", nil)
		assert.Zero(t, visible)
	}
	fake.SetMainThread(true)
	assert.Panics(t, func() { MainSend(1, "a:b:c:d:e:f:g:", nil, 1, 2, 3, 4, 5, 6, 7) }, "a call with too many arguments does not start")
	fake.SetMainThread(false)
	assert.Panics(t, func() { MainSend(1, "a:b:c:d:e:f:g:", nil, 1, 2, 3, 4, 5, 6, 7) })
	fake.SetMainThread(true)
}

func TestCardViewReportsTheMouse(t *testing.T) {
	needMac(t)
	class, events, err := CardViewClass()
	require.NoError(t, err)
	require.NotZero(t, class)
	again, _, err := CardViewClass()
	require.NoError(t, err)
	assert.Equal(t, class, again)
	if fake == nil {
		t.Skip("a view lives on the main thread of a Mac; the popup tests send it real events")
	}
	view := SendFloat(Send(class, "alloc"), "initWithFrame:", []float64{0, 0, 340, 32})
	ev := SendFloat(Class("NSEvent"), "mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
		[]float64{12.5, 7.25, 0, 1}, 1, 0, 0, 0, 0, 1)
	for sel, kind := range cardSelectors {
		Send(view, sel, ev)
		select {
		case got := <-events:
			assert.Equal(t, CardEvent{Kind: kind, View: view, X: 12.5, Y: 7.25}, got, sel)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s did not reach Go", sel)
		}
	}
	Send(view, "mouseDown:", 0xdead)
	other := Send(Send(Class("NSView"), "alloc"), "init")
	Send(other, "mouseDown:", ev)
	select {
	case got := <-events:
		t.Fatalf("a view of another class reported %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestFakeScreenAndPointer(t *testing.T) {
	d := newFakeDriver()
	d.f.SetScreen([4]float64{0, 0, 800, 600}, [4]float64{0, 50, 800, 525}, 1)
	d.f.SetPointer(10, 20, true)
	screens := d.send(d.class("NSScreen"), "screens")
	assert.EqualValues(t, 1, d.send(screens, "count"))
	assert.Zero(t, d.send(screens, "objectAtIndex:", 3))
	screen := d.send(screens, "objectAtIndex:", 0)

	float := func(obj uintptr, sel string) [4]float64 {
		iv := [8]uintptr{obj, d.sel(sel)}
		var fv [4]float64
		d.f.Call(d.msgSend, &iv, &fv, 0)
		return fv
	}
	assert.Equal(t, [4]float64{0, 0, 800, 600}, float(screen, "frame"))
	assert.Equal(t, [4]float64{0, 50, 800, 525}, float(screen, "visibleFrame"))
	assert.InDelta(t, 1.0, float(screen, "backingScaleFactor")[0], 0)
	at := float(d.class("NSEvent"), "mouseLocation")
	assert.Equal(t, [2]float64{10, 20}, [2]float64{at[0], at[1]})
	assert.EqualValues(t, ModifierControl, d.send(d.class("NSEvent"), "modifierFlags"))
	d.f.SetPointer(10, 20, false)
	assert.Zero(t, d.send(d.class("NSEvent"), "modifierFlags"))

	assert.Equal(t, d.send(d.class("NSColor"), "clearColor"), d.send(d.class("NSColor"), "clearColor"))

	floats := func(obj uintptr, sel string, fv [4]float64, args ...uintptr) uintptr {
		iv := [8]uintptr{obj, d.sel(sel)}
		copy(iv[2:], args)
		return d.f.Call(d.msgSend, &iv, &fv, 0)
	}
	panel := floats(d.send(d.class("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:", [4]float64{1, 2, 30, 40}, 128, 2, 0)
	assert.EqualValues(t, 128, d.send(panel, "styleMask"))
	assert.Equal(t, [4]float64{1, 2, 30, 40}, float(panel, "frame"))
	floats(panel, "setFrame:display:", [4]float64{5, 6, 7, 8}, 1)
	assert.Equal(t, [4]float64{5, 6, 7, 8}, float(panel, "frame"))
	assert.Zero(t, d.send(panel, "isVisible"))
	d.send(panel, "orderFrontRegardless")
	assert.EqualValues(t, 1, d.send(panel, "isVisible"))
	d.send(panel, "close")
	assert.Zero(t, d.send(panel, "isVisible"))
	view := floats(d.send(d.class("NSView"), "alloc"), "initWithFrame:", [4]float64{0, 0, 30, 40})
	assert.Equal(t, [4]float64{0, 0, 30, 40}, float(view, "frame"))
	ev := floats(d.class("NSEvent"), "mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:", [4]float64{3, 4})
	assert.NotZero(t, ev)
	assert.Zero(t, d.send(view, "mouseDown:", ev), "a view of another class reports no mouse")

	space := d.call(d.sym("CGColorSpaceCreateWithName"), 1)
	ctx := d.call(d.sym("CGBitmapContextCreate"), 0, 2, 2, 8, 0, space, 1)
	stride := d.call(d.sym("CGBitmapContextGetBytesPerRow"), ctx)
	assert.EqualValues(t, 2*4+fakeRowPad, stride)
	mem := Bytes(d.call(d.sym("CGBitmapContextGetData"), ctx), int(stride)*2)
	mem[0], mem[stride] = 7, 9
	img := d.call(d.sym("CGBitmapContextCreateImage"), ctx)
	wide, pix := d.f.Image(img)
	assert.Equal(t, 2, wide)
	assert.Equal(t, []byte{7, 0, 0, 0, 0, 0, 0, 0, 9, 0, 0, 0, 0, 0, 0, 0}, pix)
	picture := floats(d.send(d.class("NSImage"), "alloc"), "initWithCGImage:size:", [4]float64{1, 1}, img)
	assert.Equal(t, img, d.send(picture, "cgImage"))
	assert.Zero(t, d.call(d.sym("CGContextRelease"), ctx))

	d.f.SetMainThread(false)
	assert.Zero(t, d.send(d.class("NSThread"), "isMainThread"))
	assert.Zero(t, d.call(d.sym("CGBitmapContextGetData"), 0xdead))
	assert.Zero(t, d.call(d.sym("CGBitmapContextGetBytesPerRow"), 0xdead))
	assert.Zero(t, d.call(d.sym("CGBitmapContextCreateImage"), 0xdead))
}

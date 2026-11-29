package objc

import (
	"math"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fake is the in-memory runtime, or nil on a macOS host, where the tests run on the real one.
var fake *FakeHost

func TestMain(m *testing.M) {
	if runtime.GOOS != "darwin" {
		fake = NewFakeHost()
		UseHost(fake)
	}
	os.Exit(m.Run())
}

func TestNativeHostOffMac(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("this host has the Objective-C runtime; the other tests use it")
	}
	_, _, _, ok := nativeHost{}.DL()
	assert.False(t, ok, "only a macOS host passes the loader table")
	assert.False(t, nativeHost{}.Darwin())
}

// needMac loads the runtime: the real one on a Mac, the fake elsewhere.
func needMac(t *testing.T) {
	require.True(t, Available())
	require.NoError(t, Load())
}

func TestCCallByName(t *testing.T) {
	needMac(t)
	pid, err := CCall("getpid")
	require.NoError(t, err)
	if fake == nil {
		assert.Equal(t, os.Getpid(), int(pid), "the host's getpid answers for this process")
	}
}

func TestBundleIdentifier(t *testing.T) {
	needMac(t)
	Pool(func() {
		require.NoError(t, SetBundleIdentifier("io.example.beacon-test"))
		main := Send(Class("NSBundle"), "mainBundle")
		assert.Equal(t, "io.example.beacon-test", GoString(Send(main, "bundleIdentifier")))
		other := Send(Class("NSBundle"), "bundleForClass:", Class("NSString"))
		assert.NotEqual(t, "io.example.beacon-test", GoString(Send(other, "bundleIdentifier")), "only the main bundle changes")
		require.NoError(t, SetBundleIdentifier("io.example.second"), "a second call changes nothing")
		assert.Equal(t, "io.example.beacon-test", GoString(Send(main, "bundleIdentifier")))
	})
}

func TestNotificationDelegateReportsClicks(t *testing.T) {
	needMac(t)
	delegate, events, err := NotificationDelegate()
	require.NoError(t, err)
	require.NotZero(t, delegate)
	if fake == nil {
		t.Skip("only the notification center calls the delegate on a Mac; the notify tests cover it")
	}
	fake.ClickNotification("disk/full/sda", NoteActionClicked)
	select {
	case ev := <-events:
		assert.Equal(t, NoteEvent{Kind: NoteActionClicked, Hash: hashOf("disk/full/sda")}, ev)
	case <-time.After(10 * time.Second):
		t.Fatal("the click did not reach Go")
	}
}

func TestStringsRoundTrip(t *testing.T) {
	needMac(t)
	Pool(func() {
		for _, want := range []string{"", "plain", "héllo 🔴 disk"} {
			s := String(want)
			require.NotZero(t, s)
			assert.Equal(t, want, GoString(s))
			Release(s)
		}
		s := String("héllo")
		defer Release(s)
		assert.Equal(t, uintptr(5), Send(s, "length"), "length counts characters, not bytes")
		assert.Empty(t, GoString(0))
	})
}

func TestIntegerAndFloatArguments(t *testing.T) {
	needMac(t)
	Pool(func() {
		num := Class("NSNumber")
		require.NotZero(t, num)
		n := Send(num, "numberWithLongLong:", 1234567890123)
		assert.Equal(t, uintptr(1234567890123), Send(n, "longLongValue"))

		f := SendFloat(num, "numberWithDouble:", []float64{-2.75})
		assert.Equal(t, int64(-2), int64(Send(f, "longLongValue")), "a float argument travels in a float register")
		half := SendFloat(num, "numberWithDouble:", []float64{math.Pi})
		assert.Equal(t, uintptr(3), Send(half, "longLongValue"))

		data := Data([]byte{1, 2, 3, 4, 5})
		defer Release(data)
		assert.Equal(t, uintptr(5), Send(data, "length"))
		empty := Data(nil)
		defer Release(empty)
		assert.Zero(t, Send(empty, "length"))
	})
}

func TestManyCallsFromManyGoroutines(t *testing.T) {
	needMac(t)
	done := make(chan uintptr, 16)
	for i := range 16 {
		go func() {
			var sum uintptr
			Pool(func() {
				for j := range 200 {
					n := Send(Class("NSNumber"), "numberWithLongLong:", uintptr(i*1000+j))
					sum += Send(n, "longLongValue")
				}
			})
			done <- sum
		}()
	}
	var total uintptr
	for range 16 {
		total += <-done
	}
	assert.Equal(t, uintptr(16*199*200/2+1000*200*(15*16/2)), total)
}

// TestActionStubReportsTheTag sends the action method the way AppKit does,
// as a plain Objective-C message, and reads the sender's tag from Go.
func TestActionStubReportsTheTag(t *testing.T) {
	needMac(t)
	target, tags, err := ActionTarget()
	require.NoError(t, err)
	require.NotZero(t, target)
	again, _, err := ActionTarget()
	require.NoError(t, err)
	assert.Equal(t, target, again)

	Pool(func() {
		for _, want := range []uintptr{42, 7, 1 << 40} {
			item := Send(Send(Class("NSMenuItem"), "alloc"), "init")
			Send(item, "setTag:", want)
			Send(target, "performSelector:withObject:", Sel(ActionSelector), item)
			select {
			case got := <-tags:
				assert.Equal(t, want, got)
			case <-time.After(10 * time.Second):
				t.Fatal("the action did not reach Go")
			}
			Release(item)
		}
	})
}

func TestTooManyArgumentsPanics(t *testing.T) {
	assert.Panics(t, func() { call(0, nil, 1, 2, 3, 4, 5, 6, 7, 8, 9) })
	assert.Panics(t, func() { call(0, []float64{1, 2, 3, 4, 5}) })
}

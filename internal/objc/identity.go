// identity.go gives the process a bundle identifier and a notification
// delegate. Both need a method that Objective-C calls as plain C.

package objc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
)

// The words that the stubs in call_arm64.s load.
var (
	stubMainBundle        uintptr
	stubBundleID          uintptr
	stubBundleIDOrig      uintptr
	stubSelActivationType uintptr
	stubSelIdentifier     uintptr
	stubSelHash           uintptr
	stubNoteFD            uintptr
)

// The words that exceptionStub loads.
var (
	stubSelDescription uintptr
	stubSelUTF8String  uintptr
	stubSelName        uintptr
	stubStrlen         uintptr
)

var (
	bundleOnce sync.Once
	bundleErr  error

	exceptionOnce sync.Once
	exceptionErr  error
)

// ReportUncaughtExceptions makes an Objective-C exception that nothing
// catches print its description and name on standard error. Without it the
// process aborts and names no cause.
func ReportUncaughtExceptions() error {
	exceptionOnce.Do(func() {
		set, err := symbol("NSSetUncaughtExceptionHandler")
		if err != nil {
			exceptionErr = err
			return
		}
		if stubStrlen, err = symbol("strlen"); err != nil {
			exceptionErr = err
			return
		}
		stubMsgSend = fn.msgSend
		stubWrite = fn.write
		stubSelDescription = Sel("description")
		stubSelUTF8String = Sel("UTF8String")
		stubSelName = Sel("name")
		call(set, nil, exceptionStubAddr())
	})
	return exceptionErr
}

// SetBundleIdentifier makes the main bundle report id as its identifier.
func SetBundleIdentifier(id string) error {
	bundleOnce.Do(func() { bundleErr = setBundleIdentifier(id) })
	return bundleErr
}

func setBundleIdentifier(id string) error {
	getMethod, err := symbol("class_getInstanceMethod")
	if err != nil {
		return err
	}
	getImp, err := symbol("method_getImplementation")
	if err != nil {
		return err
	}
	setImp, err := symbol("method_setImplementation")
	if err != nil {
		return err
	}
	bundle := Class("NSBundle")
	method := call(getMethod, nil, bundle, Sel("bundleIdentifier"))
	if method == 0 {
		return errors.New("objc: NSBundle has no bundleIdentifier method")
	}
	stubMainBundle = Send(bundle, "mainBundle")
	stubBundleID = String(id)
	stubBundleIDOrig = call(getImp, nil, method)
	if stubMainBundle == 0 || stubBundleIDOrig == 0 {
		return errors.New("objc: cannot read the main bundle")
	}
	call(setImp, nil, method, bundleIDStubAddr())
	if got := GoString(Send(stubMainBundle, "bundleIdentifier")); got != id {
		return fmt.Errorf("objc: the main bundle reports %q after the change, not %q", got, id)
	}
	return nil
}

// method is one method of a class that newClass makes.
type method struct {
	sel   string
	types string
	imp   uintptr
}

// subclass registers a subclass of super.
func subclass(super, name string, methods []method) (ID, error) {
	var p runtime.Pinner
	defer p.Unpin()
	cls := call(fn.allocateClassPair, nil, Class(super), cstring(&p, name), 0)
	if cls == 0 {
		return 0, fmt.Errorf("objc: cannot make the class %s", name)
	}
	for _, m := range methods {
		if call(fn.addMethod, nil, cls, Sel(m.sel), m.imp, cstring(&p, m.types))&0xff == 0 {
			return 0, fmt.Errorf("objc: cannot add %s to %s", m.sel, name)
		}
	}
	call(fn.registerClassPair, nil, cls)
	return cls, nil
}

// newClass registers a subclass of NSObject and returns one instance.
func newClass(name string, methods []method) (ID, error) {
	cls, err := subclass("NSObject", name, methods)
	if err != nil {
		return 0, err
	}
	obj := Send(Send(cls, "alloc"), "init")
	if obj == 0 {
		return 0, fmt.Errorf("objc: cannot make an instance of %s", name)
	}
	return obj, nil
}

// NoteEvent is one report from the notification delegate.
type NoteEvent struct {
	Kind uintptr
	// Hash is the hash of the notification's identifier string.
	Hash uintptr
}

// The kinds of a NoteEvent.
const (
	NoteContentsClicked = 1
	NoteActionClicked   = 2
	NoteDelivered       = 100
)

var (
	noteOnce     sync.Once
	noteDelegate ID
	noteErr      error
	noteEvents   = make(chan NoteEvent, 64)
	// notePipe keeps the write end open for the life of the process.
	notePipe *os.File
)

// It reports each notification that the system showed and each click.
func NotificationDelegate() (ID, <-chan NoteEvent, error) {
	noteOnce.Do(func() { noteErr = makeNoteDelegate() })
	return noteDelegate, noteEvents, noteErr
}

func makeNoteDelegate() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	notePipe = w
	stubNoteFD = w.Fd()
	stubMsgSend = fn.msgSend
	stubWrite = fn.write
	stubSelActivationType = Sel("activationType")
	stubSelIdentifier = Sel("identifier")
	stubSelHash = Sel("hash")
	activated, delivered, present := noteStubAddrs()
	noteDelegate, err = newClass("BeaconNotificationDelegate", []method{
		{"userNotificationCenter:didActivateNotification:", "v@:@@", activated},
		{"userNotificationCenter:didDeliverNotification:", "v@:@@", delivered},
		{"userNotificationCenter:shouldPresentNotification:", "B@:@@", present},
	})
	if err != nil {
		return err
	}
	go func() {
		var buf [16]byte
		for {
			if _, err := io.ReadFull(r, buf[:]); err != nil {
				return
			}
			noteEvents <- NoteEvent{
				Kind: uintptr(binary.LittleEndian.Uint64(buf[:8])),
				Hash: uintptr(binary.LittleEndian.Uint64(buf[8:])),
			}
		}
	}()
	return nil
}

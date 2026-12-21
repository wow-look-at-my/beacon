// Package objc calls the Objective-C runtime of a macOS host from pure Go,
// with no cgo. beacon is one Actually Portable Executable: on macOS its
// loader passes the program a table of host functions that holds dlopen and
// dlsym. This package loads AppKit with them and calls objc_msgSend through
// a small assembly trampoline.
package objc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// ID is an Objective-C object or class pointer.
type ID = uintptr

// ErrUnavailable means the process does not run on a macOS arm64 host.
var ErrUnavailable = errors.New("objc: the Objective-C runtime is reachable only on a macOS arm64 host")

const (
	rtldNow    = 0x2
	rtldGlobal = 0x8
	// rtldDefault makes dlsym search every loaded image.
	rtldDefault = ^uintptr(1)

	// callStackSize is the C stack of an ordinary call.
	callStackSize = 1 << 20
	// loopStackSize is the C stack of the call that runs the AppKit loop.
	loopStackSize = 16 << 20

	utf8Encoding = 4
)

var libraries = []string{
	"/usr/lib/libobjc.A.dylib",
	"/System/Library/Frameworks/Foundation.framework/Foundation",
	"/System/Library/Frameworks/AppKit.framework/AppKit",
}

var fn struct {
	dlopen, dlsym, dlerror uintptr

	msgSend           uintptr
	getClass          uintptr
	selRegisterName   uintptr
	allocateClassPair uintptr
	addMethod         uintptr
	registerClassPair uintptr
	poolPush          uintptr
	poolPop           uintptr
	write             uintptr

	// dispatchSyncF sets both words of a call on the main thread.
	dispatchSyncF uintptr
	mainQueue     uintptr
}

// The words that actionStub in call_arm64.s loads.
var (
	stubSelTag  uintptr
	stubMsgSend uintptr
	stubFD      uintptr
	stubWrite   uintptr
)

var (
	loadOnce sync.Once
	loadErr  error

	stacks = make(chan uintptr, 8)

	selMu sync.Mutex
	sels  = map[string]uintptr{}
)

// ccall is one C call.
type ccall struct {
	fn     uintptr
	ints   [8]uintptr
	floats [8]float64
	ret    uintptr
	stack  uintptr
}

// Host is the machine under the bridge: where symbols come from and how a C
// call runs. The real one is the macOS host of the process.
type Host interface {
	DL() (dlopen, dlsym, dlerror uintptr, ok bool)
	// Call takes the float arguments in floats and puts the float results there.
	Call(fn uintptr, ints *[8]uintptr, floats *[4]float64, stack uintptr) uintptr
	Darwin() bool
}

type nativeHost struct{}

func (nativeHost) DL() (dlopen, dlsym, dlerror uintptr, ok bool) { return hostDL() }

func (nativeHost) Call(f uintptr, ints *[8]uintptr, floats *[4]float64, stack uintptr) uintptr {
	return rawCall(f, ints, floats, stack)
}

func (nativeHost) Darwin() bool { return runtime.GOOS == "darwin" }

var host Host = nativeHost{}

// UseHost replaces the host. Call it before anything else in this package, from a TestMain.
func UseHost(h Host) { host = h }

// Available reports whether the host is macOS with a usable loader table.
func Available() bool {
	_, _, _, ok := host.DL()
	return ok && host.Darwin()
}

// newStack maps a C stack and returns its top, aligned to several bytes.
func newStack(size int) (uintptr, error) {
	mem, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		return 0, fmt.Errorf("objc: map a %d byte C stack: %w", size, err)
	}
	top := uintptr(unsafe.Pointer(&mem[0])) + uintptr(size) - 64
	return top &^ 15, nil
}

func takeStack() uintptr {
	select {
	case s := <-stacks:
		return s
	default:
	}
	s, err := newStack(callStackSize)
	if err != nil {
		panic(err)
	}
	return s
}

func giveStack(s uintptr) {
	select {
	case stacks <- s:
	default:
	}
}

// call runs fn with integer and float arguments on a pooled C stack.
func call(f uintptr, floats []float64, ints ...uintptr) uintptr {
	r, _ := callRet(f, floats, ints...)
	return r
}

func checkArgs(ints []uintptr, floats []float64) {
	if len(ints) > 8 || len(floats) > 4 {
		panic(fmt.Sprintf("objc: %d integer and %d float arguments are more than the bridge passes in registers", len(ints), len(floats)))
	}
}

// callRet is call with the float results. They hold a CGFloat, an NSPoint or an NSRect that fn returns.
func callRet(f uintptr, floats []float64, ints ...uintptr) (uintptr, [4]float64) {
	checkArgs(ints, floats)
	var iv [8]uintptr
	var fv [4]float64
	copy(iv[:], ints)
	copy(fv[:], floats)
	s := takeStack()
	defer giveStack(s)
	r := host.Call(f, &iv, &fv, s)
	return r, fv
}

// cstring returns s as a NUL-terminated buffer that the pinner holds still.
func cstring(p *runtime.Pinner, s string) uintptr {
	b := append([]byte(s), 0)
	p.Pin(&b[0])
	return uintptr(unsafe.Pointer(&b[0]))
}

// goString copies a C string. The double conversion keeps vet quiet about a
// pointer that Go did not allocate.
func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

var (
	symMu sync.Mutex
	syms  = map[string]uintptr{}
)

func symbol(name string) (uintptr, error) {
	symMu.Lock()
	defer symMu.Unlock()
	if addr, ok := syms[name]; ok {
		return addr, nil
	}
	var p runtime.Pinner
	defer p.Unpin()
	addr := call(fn.dlsym, nil, rtldDefault, cstring(&p, name))
	if addr == 0 {
		return 0, fmt.Errorf("objc: the host has no symbol %s", name)
	}
	syms[name] = addr
	return addr, nil
}

// hostPointer turns a C address into a pointer.
func hostPointer(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func Global(name string) (uintptr, error) {
	if err := Load(); err != nil {
		return 0, err
	}
	addr, err := symbol(name)
	if err != nil {
		return 0, err
	}
	return *(*uintptr)(hostPointer(addr)), nil
}

// Has reports an error for a function that the host does not have.
func Has(name string) error {
	if err := Load(); err != nil {
		return err
	}
	_, err := symbol(name)
	return err
}

// Bytes is the n bytes of host memory at p.
func Bytes(p uintptr, n int) []byte { return unsafe.Slice((*byte)(hostPointer(p)), n) }

// Load opens the Objective-C runtime and AppKit. It is safe to call often.
func Load() error {
	loadOnce.Do(func() { loadErr = load() })
	return loadErr
}

func load() error {
	var ok bool
	if fn.dlopen, fn.dlsym, fn.dlerror, ok = host.DL(); !ok || !host.Darwin() {
		return ErrUnavailable
	}
	for _, lib := range libraries {
		var p runtime.Pinner
		h := call(fn.dlopen, nil, cstring(&p, lib), rtldNow|rtldGlobal)
		p.Unpin()
		if h == 0 {
			return fmt.Errorf("objc: dlopen %s: %s", lib, goString(call(fn.dlerror, nil)))
		}
	}
	for name, slot := range map[string]*uintptr{
		"objc_msgSend":             &fn.msgSend,
		"objc_getClass":            &fn.getClass,
		"sel_registerName":         &fn.selRegisterName,
		"objc_allocateClassPair":   &fn.allocateClassPair,
		"class_addMethod":          &fn.addMethod,
		"objc_registerClassPair":   &fn.registerClassPair,
		"objc_autoreleasePoolPush": &fn.poolPush,
		"objc_autoreleasePoolPop":  &fn.poolPop,
		"write":                    &fn.write,
	} {
		var err error
		if *slot, err = symbol(name); err != nil {
			return err
		}
	}
	return ReportUncaughtExceptions()
}

// CCall calls a C function of the host by name, with integer arguments.
func CCall(name string, args ...uintptr) (uintptr, error) {
	if err := Load(); err != nil {
		return 0, err
	}
	f, err := symbol(name)
	if err != nil {
		return 0, err
	}
	return call(f, nil, args...), nil
}

func Class(name string) ID {
	var p runtime.Pinner
	defer p.Unpin()
	return call(fn.getClass, nil, cstring(&p, name))
}

// Sel returns the selector for a method name.
func Sel(name string) uintptr {
	selMu.Lock()
	defer selMu.Unlock()
	if s, ok := sels[name]; ok {
		return s
	}
	var p runtime.Pinner
	defer p.Unpin()
	s := call(fn.selRegisterName, nil, cstring(&p, name))
	sels[name] = s
	return s
}

// Send calls a method whose arguments and result are pointers or integers.
func Send(obj ID, sel string, args ...uintptr) uintptr {
	return call(fn.msgSend, nil, append([]uintptr{obj, Sel(sel)}, args...)...)
}

// SendFloat calls a method that also takes CGFloat arguments. A CGSize is
// some of them.
func SendFloat(obj ID, sel string, floats []float64, args ...uintptr) uintptr {
	return call(fn.msgSend, floats, append([]uintptr{obj, Sel(sel)}, args...)...)
}

// SendRet is SendFloat for a method that returns a CGFloat, an NSPoint or an
// NSRect. The numbers come back in order.
func SendRet(obj ID, sel string, floats []float64, args ...uintptr) (uintptr, [4]float64) {
	return callRet(fn.msgSend, floats, append([]uintptr{obj, Sel(sel)}, args...)...)
}

var (
	mainOnce sync.Once
	mainErr  error
	nsThread ID
)

// MainReady finds what MainSend needs. It reports why a call cannot go to the main thread.
func MainReady() error {
	mainOnce.Do(func() {
		if mainErr = Load(); mainErr != nil {
			return
		}
		if fn.dispatchSyncF, mainErr = symbol("dispatch_sync_f"); mainErr != nil {
			return
		}
		// The symbol is the main queue itself, not a pointer to it.
		if fn.mainQueue, mainErr = symbol("_dispatch_main_q"); mainErr != nil {
			return
		}
		nsThread = Class("NSThread")
	})
	return mainErr
}

// MainSend calls a method on the main thread and waits for it. AppKit takes a
// window call only there. The main thread must run its loop, or be the
// caller. Call MainReady first.
func MainSend(obj ID, sel string, floats []float64, args ...uintptr) (uintptr, [4]float64) {
	ints := append([]uintptr{obj, Sel(sel)}, args...)
	if call(fn.msgSend, nil, nsThread, Sel("isMainThread"))&0xff != 0 {
		return callRet(fn.msgSend, floats, ints...)
	}
	checkArgs(ints, floats)
	c := &ccall{fn: fn.msgSend}
	copy(c.ints[:], ints)
	copy(c.floats[:4], floats)
	var p runtime.Pinner
	p.Pin(c)
	defer p.Unpin()
	call(fn.dispatchSyncF, nil, fn.mainQueue, uintptr(unsafe.Pointer(c)), mainCallStubAddr())
	return c.ret, [4]float64(c.floats[4:])
}

// SendLoop calls a method that runs an event loop and may never return. It
// gets a large C stack of its own.
func SendLoop(obj ID, sel string) error {
	s, err := newStack(loopStackSize)
	if err != nil {
		return err
	}
	iv := [8]uintptr{obj, Sel(sel)}
	var fv [4]float64
	host.Call(fn.msgSend, &iv, &fv, s)
	return nil
}

// String makes an NSString. The caller owns it and must Release it.
func String(s string) ID {
	b := []byte(s)
	if len(b) == 0 {
		return Send(Send(Class("NSString"), "alloc"), "init")
	}
	var p runtime.Pinner
	defer p.Unpin()
	p.Pin(&b[0])
	return Send(Send(Class("NSString"), "alloc"), "initWithBytes:length:encoding:", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), utf8Encoding)
}

// GoString copies the text of an NSString.
func GoString(s ID) string {
	if s == 0 {
		return ""
	}
	return goString(Send(s, "UTF8String"))
}

// Data makes an NSData that holds a copy of b. The caller owns it.
func Data(b []byte) ID {
	if len(b) == 0 {
		return Send(Send(Class("NSData"), "alloc"), "init")
	}
	var p runtime.Pinner
	defer p.Unpin()
	p.Pin(&b[0])
	return Send(Send(Class("NSData"), "alloc"), "initWithBytes:length:", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
}

// Release drops one reference to obj.
func Release(obj ID) {
	if obj != 0 {
		Send(obj, "release")
	}
}

// Pool runs f inside an autorelease pool, on one OS thread.
func Pool(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := call(fn.poolPush, nil)
	defer call(fn.poolPop, nil, pool)
	f()
}

// OnMain runs a one-argument method of obj on the main thread and waits for
// it.
func OnMain(obj ID, sel string, arg ID) {
	Send(obj, "performSelectorOnMainThread:withObject:waitUntilDone:", Sel(sel), arg, 1)
}

var (
	actionOnce   sync.Once
	actionTarget ID
	actionErr    error
	actionTags   = make(chan uintptr, 64)
	// actionPipe keeps the write end open for the life of the process.
	actionPipe *os.File
)

// ActionSelector is the action that a control must send to the target of ActionTarget.
const ActionSelector = "beaconAction:"

// ActionTarget returns an object whose ActionSelector method reports the tag
// of the control that sent it. Each tag arrives on the channel.
func ActionTarget() (ID, <-chan uintptr, error) {
	actionOnce.Do(func() { actionErr = makeActionTarget() })
	return actionTarget, actionTags, actionErr
}

func makeActionTarget() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	actionPipe = w
	stubFD = w.Fd()
	stubSelTag = Sel("tag")
	stubMsgSend = fn.msgSend
	stubWrite = fn.write

	var p runtime.Pinner
	defer p.Unpin()
	cls := call(fn.allocateClassPair, nil, Class("NSObject"), cstring(&p, "BeaconActionTarget"), 0)
	if cls == 0 {
		return errors.New("objc: cannot make the class BeaconActionTarget")
	}
	if call(fn.addMethod, nil, cls, Sel(ActionSelector), actionStubAddr(), cstring(&p, "v@:@"))&0xff == 0 {
		return errors.New("objc: cannot add the action method")
	}
	call(fn.registerClassPair, nil, cls)
	actionTarget = Send(Send(cls, "alloc"), "init")
	if actionTarget == 0 {
		return errors.New("objc: cannot make the action target")
	}
	go func() {
		var buf [8]byte
		for {
			if _, err := io.ReadFull(r, buf[:]); err != nil {
				return
			}
			actionTags <- uintptr(binary.LittleEndian.Uint64(buf[:]))
		}
	}()
	return nil
}

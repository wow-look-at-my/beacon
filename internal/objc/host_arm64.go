// host_arm64.go reaches the macOS host from the arm64 payload of the APE.

//go:build arm64

package objc

import (
	_ "unsafe"
)

// syslib is the table of host functions that the APE loader passes to the
// program on macOS. The layout must match the runtime's own syslib struct
// (os_cosmo_arm64.go in the Go fork), up to the last field read here.
type syslib struct {
	magic   int32
	version int32

	fork                              uintptr
	pipe                              uintptr
	clockGettime                      uintptr
	nanosleep                         uintptr
	mmap                              uintptr
	pthreadJitWriteProtectSupportedNp uintptr
	pthreadJitWriteProtectNp          uintptr
	sysIcacheInvalidate               uintptr
	pthreadCreate                     uintptr
	pthreadExit                       uintptr
	pthreadKill                       uintptr
	pthreadSigmask                    uintptr
	pthreadSetnameNp                  uintptr
	dispatchSemaphoreCreate           uintptr
	dispatchSemaphoreSignal           uintptr
	dispatchSemaphoreWait             uintptr
	dispatchWalltime                  uintptr

	pthreadSelf             uintptr
	dispatchRelease         uintptr
	raise                   uintptr
	pthreadJoin             uintptr
	pthreadYieldNp          uintptr
	pthreadStackMin         int32
	sizeofPthreadAttrT      int32
	pthreadAttrInit         uintptr
	pthreadAttrDestroy      uintptr
	pthreadAttrSetstacksize uintptr
	pthreadAttrSetguardsize uintptr

	exit      uintptr
	close     uintptr
	munmap    uintptr
	openat    uintptr
	write     uintptr
	read      uintptr
	sigaction uintptr
	pselect   uintptr
	mprotect  uintptr

	sigaltstack uintptr
	getentropy  uintptr
	semOpen     uintptr
	semUnlink   uintptr
	semClose    uintptr
	semPost     uintptr
	semWait     uintptr
	semTrywait  uintptr
	getrlimit   uintptr
	setrlimit   uintptr

	dlopen  uintptr
	dlsym   uintptr
	dlclose uintptr
	dlerror uintptr
}

const (
	syslibMagic = 's' | 'l'<<8 | 'i'<<16 | 'b'<<24
	// The dlopen fields exist from this version of the table.
	syslibDLVersion = 6
)

//go:linkname hostSyslib runtime.__syslib
var hostSyslib *syslib

// hostDL returns the host's dlopen, dlsym and dlerror. The table pointer is
// nil on every host but macOS.
func hostDL() (dlopen, dlsym, dlerror uintptr, ok bool) {
	lib := hostSyslib
	if lib == nil || lib.magic != syslibMagic || lib.version < syslibDLVersion || lib.dlopen == 0 || lib.dlsym == 0 {
		return 0, 0, 0, false
	}
	return lib.dlopen, lib.dlsym, lib.dlerror, true
}

func callOnStack(c *ccall)

// actionStubAddr returns the address of actionStub, a method in call_arm64.s that only AppKit calls.
func actionStubAddr() uintptr

func bundleIDStubAddr() uintptr

func exceptionStubAddr() uintptr

func noteStubAddrs() (activated, delivered, present uintptr)

// mainCallStubAddr returns the function that runs a ccall for libdispatch.
func mainCallStubAddr() uintptr

func cardStubAddrs() (mouse, yes uintptr)

//go:linkname runtimeEntersyscall runtime.entersyscall
func runtimeEntersyscall()

//go:linkname runtimeExitsyscall runtime.exitsyscall
func runtimeExitsyscall()

// invoke runs the call in syscall state, as syscall.Syscall does.
//
//go:nosplit
func invoke(c *ccall) {
	runtimeEntersyscall()
	callOnStack(c)
	runtimeExitsyscall()
}

func rawCall(fn uintptr, ints *[8]uintptr, floats *[4]float64, stack uintptr) uintptr {
	c := ccall{fn: fn, ints: *ints, stack: stack}
	copy(c.floats[:], floats[:])
	invoke(&c)
	copy(floats[:], c.floats[4:])
	return c.ret
}

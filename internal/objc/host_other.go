// host_other.go is the bridge on a payload that cannot run on macOS.

//go:build !arm64

package objc

func hostDL() (dlopen, dlsym, dlerror uintptr, ok bool) { return 0, 0, 0, false }

func rawCall(uintptr, *[8]uintptr, *[4]float64, uintptr) uintptr {
	panic("objc: no macOS host on this architecture")
}

func actionStubAddr() uintptr { return 0 }

func bundleIDStubAddr() uintptr { return 0 }

func exceptionStubAddr() uintptr { return 0 }

func noteStubAddrs() (activated, delivered, present uintptr) { return 0, 0, 0 }

func mainCallStubAddr() uintptr { return 0 }

func cardStubAddrs() (mouse, yes uintptr) { return 0, 0 }

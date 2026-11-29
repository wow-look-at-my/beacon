//go:build !(linux || (darwin && cgo))

// systray_none.go holds Supported.

package tray

// Supported reports whether this build can show a tray icon.
const Supported = false

// RunUI is never called when Supported is false.
func RunUI(func(ui UI)) { panic("tray: this build has no tray support") }

// Quit does nothing without tray support.
func Quit() {}

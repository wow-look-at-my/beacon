// Package popuptest gives a test a private X server and a pointer to click with.
package popuptest

import (
	"bufio"
	"image"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"github.com/stretchr/testify/require"
)

// Screen is the size of the X screen that Start makes.
var Screen = image.Pt(1280, 800)

// User is a connection that plays the person at the screen.
type User struct {
	t    *testing.T
	Conn *xgb.Conn
	Root xproto.Window
}

// Start runs an Xvfb for the test and points DISPLAY at it. It skips the
// test on a host that is not Linux.
func Start(t *testing.T) *User {
	if runtime.GOOS != "linux" {
		t.Skip("the cards are the Linux backend")
	}
	r, w, err := os.Pipe()
	require.NoError(t, err)
	cmd := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "1280x800x24", "-nolisten", "tcp")
	cmd.ExtraFiles = []*os.File{w}
	require.NoError(t, cmd.Start(), "these tests need Xvfb")
	w.Close()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	num, err := bufio.NewReader(r).ReadString('\n')
	require.NoError(t, err, "Xvfb did not report its display")
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(num))
	t.Setenv("BEACON_SCALE", "1")

	conn, err := xgb.NewConn()
	require.NoError(t, err)
	t.Cleanup(conn.Close)
	require.NoError(t, xtest.Init(conn))
	u := &User{t: t, Conn: conn, Root: xproto.Setup(conn).DefaultScreen(conn).Root}
	t.Cleanup(func() { u.Ctrl(false) })
	return u
}

// keysymControlL is the keysym of the left Ctrl key.
const keysymControlL = 0xffe3

// Ctrl presses the left Ctrl key, or lets it go.
func (u *User) Ctrl(down bool) {
	setup := xproto.Setup(u.Conn)
	keys, err := xproto.GetKeyboardMapping(u.Conn, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
	require.NoError(u.t, err)
	code := -1
	for i, sym := range keys.Keysyms {
		if sym == keysymControlL {
			code = int(setup.MinKeycode) + i/int(keys.KeysymsPerKeycode)
			break
		}
	}
	require.GreaterOrEqual(u.t, code, 0, "the X server has no left Ctrl key")
	kind := byte(xproto.KeyRelease)
	if down {
		kind = xproto.KeyPress
	}
	require.NoError(u.t, xtest.FakeInputChecked(u.Conn, kind, byte(code), 0, u.Root, 0, 0, 0).Check())
}

// Move puts the pointer at p, in screen coordinates.
func (u *User) Move(p image.Point) {
	require.NoError(u.t, xtest.FakeInputChecked(u.Conn, xproto.MotionNotify, 0, 0, u.Root, int16(p.X), int16(p.Y), 0).Check())
}

// Click moves the pointer to p and clicks the left button.
func (u *User) Click(p image.Point) {
	u.Move(p)
	for _, kind := range []byte{xproto.ButtonPress, xproto.ButtonRelease} {
		require.NoError(u.t, xtest.FakeInputChecked(u.Conn, kind, 1, 0, u.Root, 0, 0, 0).Check())
	}
}

// Under returns the top-level window under the pointer, or zero for none.
func (u *User) Under() xproto.Window {
	ptr, err := xproto.QueryPointer(u.Conn, u.Root).Reply()
	require.NoError(u.t, err)
	return ptr.Child
}

// Windows lists the mapped top-level windows with where each is.
func (u *User) Windows() map[xproto.Window]image.Rectangle {
	tree, err := xproto.QueryTree(u.Conn, u.Root).Reply()
	require.NoError(u.t, err)
	out := map[xproto.Window]image.Rectangle{}
	for _, w := range tree.Children {
		attr, err := xproto.GetWindowAttributes(u.Conn, w).Reply()
		if err != nil || attr.MapState != xproto.MapStateViewable {
			continue
		}
		g, err := xproto.GetGeometry(u.Conn, xproto.Drawable(w)).Reply()
		if err != nil {
			continue
		}
		out[w] = image.Rect(int(g.X), int(g.Y), int(g.X)+int(g.Width), int(g.Y)+int(g.Height))
	}
	return out
}

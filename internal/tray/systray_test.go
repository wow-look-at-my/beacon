package tray

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func privateBus(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the StatusNotifierItem tray is the Linux backend; the macOS backend has its own tests")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start(), "these tests need dbus-daemon")
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
}

// findLabel walks a dbusmenu layout for the item with the given label.
func findLabel(node []any, label string) (int32, bool) {
	id, _ := node[0].(int32)
	props, _ := node[1].(map[string]dbus.Variant)
	if l, ok := props["label"]; ok && l.Value() == label {
		return id, true
	}
	kids, _ := node[2].([]dbus.Variant)
	for _, k := range kids {
		if child, ok := k.Value().([]any); ok {
			if id, ok := findLabel(child, label); ok {
				return id, true
			}
		}
	}
	return 0, false
}

func TestSystrayMenuOverDBus(t *testing.T) {
	privateBus(t)
	require.ErrorContains(t, CheckHost(), "no tray host")

	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.RequestName(watcherName, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.NoError(t, CheckHost())

	clicked := make(chan string, 4)
	ready := make(chan UI, 1)
	done := make(chan struct{})
	go func() {
		assert.NoError(t, RunUI(func(ui UI) { ready <- ui }))
		close(done)
	}()
	var ui UI
	select {
	case ui = <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("tray did not start")
	}
	ui.SetIcon(RenderIcon(IconSpec{Fill: colorPage, Label: "1"}))
	ui.SetTooltip("beacon: 1 firing")
	// A rebuild removes the items. That must never run an old handler.
	for range 50 {
		ui.SetMenu([]MenuItem{{Title: "old", OnClick: func() { clicked <- "old" }}, {Title: "old too", OnClick: func() { clicked <- "old" }}})
	}
	ui.SetMenu([]MenuItem{
		{Title: "1 firing", Disabled: true},
		{Separator: true},
		{Title: "disk full", Children: []MenuItem{
			{Title: "Ack", OnClick: func() { clicked <- "ack" }},
			{Separator: true},
			{Title: "Resolve", OnClick: func() { clicked <- "resolve" }},
		}},
		{Title: "Quit tray", OnClick: func() { clicked <- "quit" }},
	})

	menu := conn.Object(fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid()), "/StatusNotifierItem/menu")
	var layout []any
	require.Eventually(t, func() bool {
		var rev uint32
		var root []any
		call := menu.Call("com.canonical.dbusmenu.GetLayout", 0, int32(0), int32(-1), []string{})
		if call.Err != nil || call.Store(&rev, &root) != nil {
			return false
		}
		_, ok := findLabel(root, "Ack")
		layout = root
		return ok
	}, 10*time.Second, 50*time.Millisecond)
	_, hasOld := findLabel(layout, "old")
	assert.False(t, hasOld, "a rebuild drops the old items")

	ack, ok := findLabel(layout, "Ack")
	require.True(t, ok)
	require.NoError(t, menu.Call("com.canonical.dbusmenu.Event", 0, ack, "clicked", dbus.MakeVariant(""), uint32(0)).Err)
	select {
	case got := <-clicked:
		assert.Equal(t, "ack", got)
	case <-time.After(5 * time.Second):
		t.Fatal("the click did not reach the handler")
	}

	Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunUI did not return after Quit")
	}
}

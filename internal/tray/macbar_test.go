package tray

import (
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeHelper(t *testing.T) {
	old := helperCommand
	helperCommand = func(string) *exec.Cmd { return exec.Command("/bin/sh", "testdata/fakebar.sh") }
	t.Cleanup(func() { helperCommand = old })
}

func startBar(t *testing.T) (*macBar, chan error) {
	ready := make(chan UI, 1)
	done := make(chan error, 1)
	go func() { done <- runMacBar(func(ui UI) { ready <- ui }) }()
	select {
	case ui := <-ready:
		return ui.(*macBar), done
	case err := <-done:
		require.NoError(t, err, "the helper stopped before it was ready")
	case <-time.After(20 * time.Second):
		t.Fatal("the helper never reported ready")
	}
	return nil, nil
}

func waitApplied(t *testing.T, b *macBar) {
	b.mu.Lock()
	want := b.seq
	b.mu.Unlock()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case got := <-b.applied:
			if got >= want {
				return
			}
		case <-deadline:
			t.Fatalf("the helper never applied message %d", want)
		}
	}
}

func TestMacBarProtocol(t *testing.T) {
	fakeHelper(t)
	bar, done := startBar(t)
	clicked := make(chan string, 2)
	bar.SetIcon(RenderIcon(IconSpec{Fill: colorPage, Label: "1"}))
	bar.SetTooltip("beacon: 1 firing")
	bar.SetMenu([]MenuItem{
		{Title: "1 firing", Disabled: true},
		{Separator: true},
		{Title: "🔴 disk full", Children: []MenuItem{{Title: "Ack", OnClick: func() { clicked <- "ack" }}}},
		{Title: "Quit tray", OnClick: func() { clicked <- "quit" }},
	})
	select {
	case got := <-clicked:
		assert.Equal(t, "quit", got, "the stand-in clicks the last item")
	case <-time.After(10 * time.Second):
		t.Fatal("the click did not reach its handler")
	}
	bar.SetIcon(RenderIcon(IconSpec{Fill: colorClear, Ring: true}))
	bar.SetMenu(nil)
	bar.SetTooltip("bad")
	waitApplied(t, bar)
	require.Eventually(t, func() bool {
		bar.mu.Lock()
		defer bar.mu.Unlock()
		return len(bar.helperErrs) == 1
	}, 5*time.Second, 10*time.Millisecond)

	Quit()
	select {
	case err := <-done:
		require.NoError(t, err, "a quit is a clean stop")
	case <-time.After(10 * time.Second):
		t.Fatal("the bar did not stop after Quit")
	}
}

func TestMacBarHelperDeathIsAnError(t *testing.T) {
	fakeHelper(t)
	bar, done := startBar(t)
	bar.SetTooltip("die")
	select {
	case err := <-done:
		require.ErrorContains(t, err, "the menu bar helper stopped")
		require.ErrorContains(t, err, "helper crashed")
	case <-time.After(10 * time.Second):
		t.Fatal("the bar kept running without its helper")
	}
}

func TestMacBarHelperMissing(t *testing.T) {
	old := helperCommand
	helperCommand = func(string) *exec.Cmd { return exec.Command("/nonexistent/osascript") }
	defer func() { helperCommand = old }()
	require.ErrorContains(t, runMacBar(func(UI) {}), "start the menu bar helper")
}

func TestAsciiJSON(t *testing.T) {
	assert.Equal(t, `{"t":"aé🔴"}`, string(asciiJSON([]byte(`{"t":"aé🔴"}`))))
}

// TestMacBarRealHelper runs the real macbar.js under the system osascript.
// It proves that the script loads, makes the status item, and applies an
// icon, a tooltip and a nested menu with no error.
func TestMacBarRealHelper(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the menu bar helper needs macOS; TestMacBarProtocol covers the protocol on this host")
	}
	bar, done := startBar(t)
	bar.SetIcon(RenderIcon(IconSpec{Fill: colorPage, Label: "2"}))
	bar.SetTooltip("beacon: 2 firing")
	bar.SetMenu([]MenuItem{
		{Title: "2 firing", Disabled: true},
		{Separator: true},
		{Title: "🔴 disk full", Children: []MenuItem{
			{Title: "Ack", OnClick: func() {}},
			{Separator: true},
			{Title: "Resolve", OnClick: func() {}},
		}},
		{Title: "Quit tray", OnClick: func() {}},
	})
	bar.SetMenu([]MenuItem{{Title: "All clear", Disabled: true}})
	waitApplied(t, bar)
	bar.mu.Lock()
	errs := bar.helperErrs
	bar.mu.Unlock()
	assert.Empty(t, errs, "the helper applied every message")

	Quit()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("the helper did not exit when its stdin closed")
	}
}

// macbar.go drives the macOS menu bar item through a helper process.

package tray

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

//go:embed macbar.js
var macBarScript []byte

// helperCommand starts the menu bar helper for a script file.
var helperCommand = func(script string) *exec.Cmd {
	return exec.Command("osascript", "-l", "JavaScript", script)
}

type barItem struct {
	ID        int       `json:"id,omitempty"`
	Title     string    `json:"title,omitempty"`
	Disabled  bool      `json:"disabled,omitempty"`
	Separator bool      `json:"separator,omitempty"`
	Children  []barItem `json:"children,omitempty"`
}

type barMessage struct {
	Seq     int       `json:"seq"`
	Icon    string    `json:"icon,omitempty"`
	Tooltip *string   `json:"tooltip,omitempty"`
	Menu    *[]barItem `json:"menu,omitempty"`
}

type barReply struct {
	Ready   bool   `json:"ready"`
	Applied int    `json:"applied"`
	Click   int    `json:"click"`
	Error   string `json:"error"`
}

// macBar is the macOS backend. Each UI call is one message to the helper.
type macBar struct {
	dir   string
	stdin io.WriteCloser

	mu      sync.Mutex
	seq     int
	nextID  int
	clicks  map[int]func()
	icon    string
	applied chan int
	// helperErrs holds each message the helper could not apply.
	helperErrs []string
}

func (b *macBar) send(m barMessage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	m.Seq = b.seq
	raw, err := json.Marshal(m)
	if err == nil {
		_, err = b.stdin.Write(append(asciiJSON(raw), '\n'))
	}
	if err != nil {
		slog.Error("menu bar helper write failed", "err", err)
	}
}

// asciiJSON rewrites every non-ASCII character of a JSON document as a
// \u escape. The helper decodes each pipe read on its own, and a read that
// ends inside a multi-byte character would not decode.
func asciiJSON(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	for _, r := range string(raw) {
		if r < utf8.RuneSelf {
			out = append(out, byte(r))
			continue
		}
		if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
			out = fmt.Appendf(out, `\u%04x\u%04x`, r1, r2)
			continue
		}
		out = fmt.Appendf(out, `\u%04x`, r)
	}
	return out
}

func (b *macBar) SetIcon(png []byte) {
	b.mu.Lock()
	b.seq++
	path := filepath.Join(b.dir, fmt.Sprintf("icon-%d.png", b.seq))
	old := b.icon
	b.icon = path
	b.mu.Unlock()
	if err := os.WriteFile(path, png, 0o600); err != nil {
		slog.Error("menu bar icon write failed", "err", err)
		return
	}
	b.send(barMessage{Icon: path})
	if old != "" {
		os.Remove(old)
	}
}

func (b *macBar) SetTooltip(text string) { b.send(barMessage{Tooltip: &text}) }

// SetMenu sends the whole menu. Each clickable item gets a fresh ID, so a
// click on a menu that was since replaced finds no handler and is dropped.
func (b *macBar) SetMenu(items []MenuItem) {
	b.mu.Lock()
	b.clicks = map[int]func(){}
	menu := b.convert(items)
	b.mu.Unlock()
	if menu == nil {
		menu = []barItem{}
	}
	b.send(barMessage{Menu: &menu})
}

func (b *macBar) convert(items []MenuItem) []barItem {
	var out []barItem
	for _, it := range items {
		if it.Separator {
			out = append(out, barItem{Separator: true})
			continue
		}
		bi := barItem{Title: it.Title, Disabled: it.Disabled, Children: b.convert(it.Children)}
		if it.OnClick != nil {
			b.nextID++
			bi.ID = b.nextID
			b.clicks[bi.ID] = it.OnClick
		}
		out = append(out, bi)
	}
	return out
}

func (b *macBar) read(out io.Reader, ready chan<- struct{}) error {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r barReply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			slog.Error("menu bar helper sent a bad line", "line", sc.Text(), "err", err)
			continue
		}
		switch {
		case r.Ready:
			close(ready)
		case r.Error != "":
			slog.Error("menu bar helper reported an error", "err", r.Error)
			b.mu.Lock()
			b.helperErrs = append(b.helperErrs, r.Error)
			b.mu.Unlock()
		case r.Click != 0:
			b.mu.Lock()
			f := b.clicks[r.Click]
			b.mu.Unlock()
			if f != nil {
				go f()
			}
		case r.Applied != 0:
			select {
			case b.applied <- r.Applied:
			default:
			}
		}
	}
	return sc.Err()
}

// runMacBar starts the helper and blocks until quit runs. A helper that
// exits on its own is an error: the icon is gone, and the caller must not
// keep running without it.
func runMacBar(start func(ui UI)) error {
	dir, err := os.MkdirTemp("", "beacon-menubar-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "macbar.js")
	if err := os.WriteFile(script, macBarScript, 0o600); err != nil {
		return err
	}
	cmd := helperCommand(script)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the menu bar helper: %w", err)
	}
	bar := &macBar{dir: dir, stdin: stdin, clicks: map[int]func(){}, applied: make(chan int, 64)}
	var quitOnce sync.Once
	quit := make(chan struct{})
	setQuit(func() { quitOnce.Do(func() { close(quit); stdin.Close() }) })

	ready := make(chan struct{})
	readErr := make(chan error, 1)
	go func() { readErr <- bar.read(stdout, ready) }()
	go func() {
		select {
		case <-ready:
			start(bar)
		case <-quit:
		}
	}()
	rerr := <-readErr
	werr := cmd.Wait()
	select {
	case <-quit:
		return nil
	default:
	}
	return fmt.Errorf("the menu bar helper stopped: %w", errors.Join(rerr, werr, stderr.err()))
}

// limitedBuffer keeps the first part of the helper's stderr for the error.
type limitedBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := 2048 - len(l.buf); room > 0 {
		l.buf = append(l.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (l *limitedBuffer) err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) == 0 {
		return nil
	}
	return errors.New(string(l.buf))
}

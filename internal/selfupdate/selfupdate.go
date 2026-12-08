// Package selfupdate finds a new binary in place of the one that runs, as
// after brew upgrade, and checks that it starts. The daemon and the tray use
// it to restart on the new binary in place.
package selfupdate

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/wow-look-at-my/beacon/internal/install"
)

// Poll is the default wait between looks at the binary.
const Poll = 2 * time.Second

// PreflightFlag makes `beacon daemon` and `beacon tray` check their arguments and exit.
const PreflightFlag = "--preflight"

// probeRetry is the wait before a binary that failed its probe gets one more.
const probeRetry = time.Minute

// probeTimeout bounds one probe.
const probeTimeout = time.Minute

// sameFile reports whether a and b are one file with the same size and time.
func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Look is what one look at the binary found.
type Look int

const (
	Running Look = iota
	Missing
	Changing
	New
)

// Watcher finds a new binary at a path. Homebrew links the new version in
// place of the one, so the path names the new file after an upgrade.
type Watcher struct {
	// Path is the path that starts the program, such as the Homebrew link.
	Path    string
	running os.FileInfo
	// seen is the new file of the last look.
	seen os.FileInfo
}

// NewWatcher watches path. running is the file this process runs.
func NewWatcher(path string, running os.FileInfo) *Watcher {
	return &Watcher{Path: path, running: running}
}

// Self returns a watcher for the binary of this process, from os.Executable
// and os.Args[0]. Under Homebrew it watches the link, not the Cellar path.
func Self() (*Watcher, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find the running binary: %w", err)
	}
	path, err := install.StableExe(exe, os.Args[0])
	if err != nil {
		return nil, fmt.Errorf("resolve the binary path %s: %w", exe, err)
	}
	running, err := os.Stat(exe)
	if err != nil {
		return nil, fmt.Errorf("read the running binary: %w", err)
	}
	return NewWatcher(path, running), nil
}

// Look stats the path once.
func (w *Watcher) Look() (Look, os.FileInfo) {
	cur, err := os.Stat(w.Path)
	switch {
	case err != nil:
		w.seen = nil
		return Missing, nil
	case sameFile(cur, w.running):
		w.seen = nil
		return Running, cur
	case w.seen == nil || !sameFile(cur, w.seen):
		w.seen = cur
		return Changing, cur
	}
	return New, cur
}

// Hooks tell the owner what Follow found.
type Hooks struct {
	// Failed runs when a new binary fails its probe. The process keeps the binary that runs.
	Failed func(err error)
	// Back runs when the running binary is in place again after a failure.
	Back func()
}

// Follow looks at the binary every poll until ctx ends. It returns the path
// when a new binary there passes its probe: /bin/sh <path> args PreflightFlag.
// A binary that fails gets one more probe after probeRetry, or as soon as
// the file changes again.
func (w *Watcher) Follow(ctx context.Context, poll time.Duration, args []string, h Hooks) (string, bool) {
	var failed os.FileInfo
	var failedAt time.Time
	missing := false
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", false
		case <-t.C:
		}
		state, cur := w.Look()
		if (state == Missing) != missing {
			missing = state == Missing
			if missing {
				slog.Warn("the binary is gone; this process follows it again once a file is there", "binary", w.Path)
			}
		}
		if state == Running && failed != nil {
			failed = nil
			if h.Back != nil {
				h.Back()
			}
		}
		if state != New || (failed != nil && sameFile(cur, failed) && time.Since(failedAt) < probeRetry) {
			continue
		}
		if err := Probe(ctx, w.Path, args); err != nil {
			if ctx.Err() != nil {
				return "", false
			}
			failed, failedAt = cur, time.Now()
			slog.Error("the new binary does not start; this process keeps the one that runs", "binary", w.Path, "err", err)
			if h.Failed != nil {
				h.Failed(err)
			}
			continue
		}
		return w.Path, true
	}
}

// Probe runs /bin/sh <path> args PreflightFlag. It proves that the binary
// starts and takes the arguments.
func Probe(ctx context.Context, path string, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	argv := append(append([]string{path}, args...), PreflightFlag)
	out, err := exec.CommandContext(ctx, "/bin/sh", argv...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, tailText(msg, 300))
		}
		return err
	}
	return nil
}

func tailText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// Argv is the command line that restarts the program at path with args. An
// APE starts through a shell.
func Argv(path string, args []string) []string {
	return append([]string{"/bin/sh", path}, args...)
}

// upgrade.go holds the in-place upgrade: the daemon follows its own binary.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/server"
)

// UpgradePoll is the default wait between looks at the binary.
const UpgradePoll = 2 * time.Second

// PreflightFlag makes `beacon daemon` check its arguments and exit.
const PreflightFlag = "--preflight"

// ListenFDEnv names the descriptor of the TCP listener that the process hands to the new one.
const ListenFDEnv = "BEACON_LISTEN_FD"

// probeRetry is the wait before a binary that failed its probe gets one more.
const probeRetry = time.Minute

// probeTimeout bounds one probe.
const probeTimeout = time.Minute

// shutdownWait bounds the wait for requests in flight before the exec.
const shutdownWait = 5 * time.Second

// upgradeSpec is the alert that says a new binary does not start.
var upgradeSpec = alert.EmitSpec{Source: "beacon", Rule: "upgrade", Key: "binary"}

// sameFile reports whether a and b are one file with the same size and time.
func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// look is what one look at the binary found.
type look int

const (
	lookRunning look = iota
	lookMissing
	lookChanging
	lookNew
)

// binaryWatch finds a new binary at a path. Homebrew links the new version in
// place of the one, so the path names the new file after an upgrade.
type binaryWatch struct {
	path    string
	running os.FileInfo
	// seen is the new file of the last look.
	seen os.FileInfo
}

func (w *binaryWatch) look() (look, os.FileInfo) {
	cur, err := os.Stat(w.path)
	switch {
	case err != nil:
		w.seen = nil
		return lookMissing, nil
	case sameFile(cur, w.running):
		w.seen = nil
		return lookRunning, cur
	case w.seen == nil || !sameFile(cur, w.seen):
		w.seen = cur
		return lookChanging, cur
	}
	return lookNew, cur
}

// watchBinary looks at the binary every poll. It sends the path on found when
// a new binary there passes its probe. A binary that fails its probe raises
// the upgrade alert, and the daemon keeps the running one.
func (d *Daemon) watchBinary(ctx context.Context, w *binaryWatch, poll time.Duration, found chan<- string) {
	var failed os.FileInfo
	var failedAt time.Time
	raised, missing := false, false
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		state, cur := w.look()
		if (state == lookMissing) != missing {
			missing = state == lookMissing
			if missing {
				slog.Warn("the binary is gone; the daemon follows it again once a file is there", "binary", w.path)
			}
		}
		if state == lookRunning && raised {
			raised = false
			d.resolveUpgradeAlert()
		}
		if state != lookNew || (failed != nil && sameFile(cur, failed) && time.Since(failedAt) < probeRetry) {
			continue
		}
		if err := d.probe(ctx, w.path); err != nil {
			if ctx.Err() != nil {
				return
			}
			failed, failedAt, raised = cur, time.Now(), true
			slog.Error("the new binary does not start; the daemon keeps the running one", "binary", w.path, "err", err)
			spec := upgradeSpec
			spec.Severity = alert.Banner
			spec.Title = "beacon: the new binary does not start"
			spec.Body = fmt.Sprintf("%s: %v. The daemon keeps the version that runs.", w.path, err)
			if _, err := d.Eng.Emit(spec, time.Now()); err != nil {
				slog.Error("cannot raise the upgrade alert", "err", err)
			}
			continue
		}
		select {
		case found <- w.path:
		case <-ctx.Done():
		}
		return
	}
}

// resolveUpgradeAlert resolves the upgrade alert, if one is up.
func (d *Daemon) resolveUpgradeAlert() {
	spec := upgradeSpec
	spec.Resolve = true
	if _, err := d.Eng.Emit(spec, time.Now()); err != nil && !errors.Is(err, alert.ErrNotFound) {
		slog.Error("cannot resolve the upgrade alert", "err", err)
	}
}

// probe runs the binary at path with the daemon's own arguments and
// PreflightFlag. It proves that the new binary starts and takes them.
func (d *Daemon) probe(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	args := append([]string{path}, d.opts.Args...)
	out, err := exec.CommandContext(ctx, "/bin/sh", append(args, PreflightFlag)...).CombinedOutput()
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

// reexec replaces this process with the binary at path, with the same
// arguments. The PID stays, so systemd and launchd see no restart. The TCP
// socket stays open across the exec: a client that connects in the gap waits
// in its backlog. Each event stream gets server.EventRestart, and the client
// opens it again on the new process. reexec returns only when the exec fails.
func (d *Daemon) reexec(path string, servers []*http.Server, tcp net.Listener) error {
	slog.Info("a new binary is in place; the daemon restarts on it in place", "binary", path)
	d.Runner.Stop()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, ListenFDEnv+"=") })
	if tcp != nil {
		fd, err := inheritable(tcp)
		if err != nil {
			slog.Error("cannot keep the TCP listener open across the exec; TCP clients see a short gap", "err", err)
		} else {
			env = append(env, ListenFDEnv+"="+strconv.Itoa(fd))
		}
	}
	d.endStreams()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	for _, s := range servers {
		if err := s.Shutdown(ctx); err != nil {
			slog.Warn("requests still ran at the exec", "err", err)
			s.Close()
		}
	}
	cancel()
	d.Runner.Stop()
	if err := d.Store.Close(); err != nil {
		slog.Error("closing the state database", "err", err)
	}
	argv := append([]string{"/bin/sh", path}, d.opts.Args...)
	return fmt.Errorf("exec %s: %w", path, d.execve("/bin/sh", argv, env))
}

// endStreams closes the listeners, then ends every event stream with
// server.EventRestart.
func (d *Daemon) endStreams() {
	d.mu.Lock()
	ls := d.listeners
	d.mu.Unlock()
	for _, l := range ls {
		l.Close()
	}
	d.Hub.Close(server.Message{Name: server.EventRestart})
}

// inheritable returns a copy of the listener's descriptor that an exec keeps
// open. dup(2) gives a descriptor without close-on-exec.
func inheritable(l net.Listener) (int, error) {
	sc, ok := l.(syscall.Conn)
	if !ok {
		return -1, fmt.Errorf("listener %T has no descriptor", l)
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return -1, err
	}
	fd, dupErr := -1, error(nil)
	if err := rc.Control(func(s uintptr) { fd, dupErr = syscall.Dup(int(s)) }); err != nil {
		return -1, err
	}
	return fd, dupErr
}

// inheritedListener returns the TCP listener that the process handed over, or
// nil. It removes ListenFDEnv, so no check inherits it.
func inheritedListener() net.Listener {
	s, ok := os.LookupEnv(ListenFDEnv)
	if !ok {
		return nil
	}
	os.Unsetenv(ListenFDEnv)
	fd, err := strconv.Atoi(s)
	if err != nil || fd < 0 {
		slog.Error("bad listener descriptor from the old process; the daemon opens a new listener", "env", ListenFDEnv, "value", s)
		return nil
	}
	f := os.NewFile(uintptr(fd), "tcp listener")
	defer f.Close()
	l, err := net.FileListener(f)
	if err != nil {
		slog.Error("the listener from the old process is unusable; the daemon opens a new one", "err", err)
		return nil
	}
	return l
}

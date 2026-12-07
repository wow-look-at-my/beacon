// Package daemon wires the engine, store, runner and API into one process.
package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/config"
	"github.com/wow-look-at-my/beacon/internal/runner"
	"github.com/wow-look-at-my/beacon/internal/server"
	"github.com/wow-look-at-my/beacon/internal/store"
	ipc "github.com/wow-look-at-my/go-ipc"
)

// Options configures a daemon.
type Options struct {
	ConfigPath string
	StatePath  string
	// IPCName is the go-ipc name for clients on this machine.
	IPCName string
	// Listen is a TCP address for other machines. Empty means none.
	Listen  string
	Token   string
	TLSCert string
	TLSKey  string
	Tick    time.Duration
	// Exe is the path that starts the daemon, such as the Homebrew link.
	Exe string
	// Running is the file this process runs. It is Exe or the target of Exe.
	Running string
	// Args are the arguments after the program name. The restart uses them.
	Args []string
	// UpgradePoll is the wait between looks at Exe.
	UpgradePoll time.Duration
}

// Daemon is a running daemon.
type Daemon struct {
	opts   Options
	Eng    *alert.Engine
	Store  *store.Store
	Runner *runner.Runner
	Hub    *server.Hub

	mu  sync.Mutex
	cfg *config.Config
	// listeners are the listeners that Run serves.
	listeners []net.Listener

	// watch is nil when the daemon does not follow its binary.
	watch *binaryWatch
	// execve replaces the process. It is syscall.Exec outside tests.
	execve func(argv0 string, argv, envv []string) error
}

// New opens the state and builds the parts. It starts nothing.
func New(opts Options) (*Daemon, error) {
	if opts.Tick <= 0 {
		opts.Tick = 5 * time.Second
	}
	if opts.UpgradePoll <= 0 {
		opts.UpgradePoll = UpgradePoll
	}
	if opts.Listen != "" && opts.Token == "" {
		return nil, errors.New("a TCP listener needs a token")
	}
	if err := CheckTLS(opts.TLSCert, opts.TLSKey); err != nil {
		return nil, err
	}
	var watch *binaryWatch
	if opts.Exe != "" {
		running, err := os.Stat(opts.Running)
		if err != nil {
			slog.Error("cannot read the running binary; an upgrade needs a restart of the daemon", "binary", opts.Running, "err", err)
		} else {
			watch = &binaryWatch{path: opts.Exe, running: running}
		}
	}
	if err := os.MkdirAll(filepath.Dir(opts.StatePath), 0o700); err != nil {
		return nil, err
	}
	st, err := store.Open(opts.StatePath)
	if err != nil {
		return nil, err
	}
	d := &Daemon{opts: opts, Store: st, Hub: server.NewHub(), watch: watch, execve: syscall.Exec}
	d.Eng = alert.New(d.sink, nil)
	saved, err := st.Alerts()
	if err != nil {
		st.Close()
		return nil, err
	}
	d.Eng.Load(saved)
	paused, err := st.Time(server.PauseKey)
	if err != nil {
		st.Close()
		return nil, err
	}
	d.Eng.Pause(paused, time.Now())
	d.Runner = runner.New(d.Eng, time.Now)
	return d, nil
}

// CheckTLS reports a certificate without its key, or a key without its
// certificate.
func CheckTLS(cert, key string) error {
	if (cert == "") != (key == "") {
		return errors.New("--tls-cert and --tls-key go together")
	}
	return nil
}

// sink persists each event and sends it to every client. A failed write is
// logged at error level: the alert still reaches the clients.
func (d *Daemon) sink(ev alert.Event) {
	if err := d.Store.Apply(ev); err != nil {
		slog.Error("state write failed; this change is lost on restart", "alert", ev.Alert.ID, "err", err)
	}
	d.Hub.Publish(server.Message{Name: string(ev.Kind), Data: ev})
}

// Reload reads the config file and restarts the sources. A file that does
// not parse leaves the running config in place.
func (d *Daemon) Reload() error {
	cfg, err := config.Load(d.opts.ConfigPath)
	if errors.Is(err, os.ErrNotExist) {
		slog.Warn("no monitor file; running with no checks. Pushed events (beacon emit) still work", "path", d.opts.ConfigPath)
		cfg, err = &config.Config{Path: d.opts.ConfigPath}, nil
	}
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.cfg = cfg
	d.mu.Unlock()
	d.Eng.SetMuted(cfg.Muted)
	d.Eng.Reconcile(cfg.Known, time.Now())
	d.Runner.Start(cfg)
	slog.Info("config loaded", "path", cfg.Path, "checks", len(cfg.Checks), "streams", len(cfg.Streams), "quiet", len(cfg.Quiet))
	return nil
}

// Server returns the API for this daemon.
func (d *Daemon) Server() *server.Server {
	return &server.Server{Eng: d.Eng, Store: d.Store, Runner: d.Runner, Hub: d.Hub, Reload: d.Reload, Now: time.Now}
}

// ListenLocal opens the go-ipc listener that local trays and commands
// dial. go-ipc replaces what a dead daemon left behind. A live daemon on
// the name is an error.
func ListenLocal(name string) (net.Listener, error) {
	l, err := ipc.ListenStream(name)
	if errors.Is(err, ipc.ErrInUse) {
		return nil, fmt.Errorf("another daemon already listens on ipc:%s", name)
	}
	if err != nil {
		return nil, err
	}
	return l, nil
}

// Run serves until ctx ends.
func (d *Daemon) Run(ctx context.Context) error {
	inherited := inheritedListener()
	if inherited != nil && d.opts.Listen == "" {
		inherited.Close()
		inherited = nil
	}
	if err := d.Reload(); err != nil {
		if inherited != nil {
			inherited.Close()
		}
		return err
	}
	defer d.Runner.Stop()
	defer d.Store.Close()
	// This process runs the binary that is in place now.
	d.resolveUpgradeAlert()

	srv := d.Server()
	errc := make(chan error, 2)
	var servers []*http.Server

	ul, err := ListenLocal(d.opts.IPCName)
	if err != nil {
		if inherited != nil {
			inherited.Close()
		}
		return err
	}
	us := &http.Server{Handler: srv.Handler(""), ReadHeaderTimeout: 10 * time.Second}
	servers = append(servers, us)
	go func() { errc <- us.Serve(ul) }()
	slog.Info("listening", "ipc", d.opts.IPCName)

	var tl net.Listener
	if d.opts.Listen != "" {
		tl = inherited
		if tl == nil {
			if tl, err = net.Listen("tcp", d.opts.Listen); err != nil {
				us.Close()
				return err
			}
		}
		ts := &http.Server{Handler: srv.Handler(d.opts.Token), ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, ts)
		go func() {
			if d.opts.TLSCert != "" {
				errc <- ts.ServeTLS(tl, d.opts.TLSCert, d.opts.TLSKey)
				return
			}
			errc <- ts.Serve(tl)
		}()
		scheme := "http"
		if d.opts.TLSCert != "" {
			scheme = "https"
		}
		slog.Info("listening", "url", scheme+"://"+tl.Addr().String(), "auth", "bearer token")
	}
	d.mu.Lock()
	d.listeners = []net.Listener{ul}
	if tl != nil {
		d.listeners = append(d.listeners, tl)
	}
	d.mu.Unlock()

	upgraded := make(chan string, 1)
	if d.watch != nil {
		watchCtx, stopWatch := context.WithCancel(ctx)
		defer stopWatch()
		go d.watchBinary(watchCtx, d.watch, d.opts.UpgradePoll, upgraded)
	}

	tick := time.NewTicker(d.opts.Tick)
	defer tick.Stop()
	defer func() {
		for _, s := range servers {
			s.Close()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-errc:
			return fmt.Errorf("server stopped: %w", err)
		case now := <-tick.C:
			d.Eng.Tick(now)
		case path := <-upgraded:
			return d.reexec(path, servers, tl)
		}
	}
}

// LoadOrCreateToken reads the token file. A missing file gets a new random
// token, written with a later mode.
func LoadOrCreateToken(path string) (token string, created bool, err error) {
	b, err := os.ReadFile(path)
	if err == nil {
		t := strings.TrimSpace(string(b))
		if t == "" {
			return "", false, fmt.Errorf("token file %s is empty", path)
		}
		return t, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", false, err
	}
	t := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, []byte(t+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return t, true, nil
}

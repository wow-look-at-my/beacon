package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/daemon"
	"github.com/wow-look-at-my/beacon/internal/install"
	"github.com/wow-look-at-my/beacon/internal/paths"
)

var daemonFlags struct {
	config  string
	state   string
	ipcName string
	listen  string
	tlsCert string
	tlsKey  string

	preflight   bool
	upgradePoll time.Duration
}

var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Run the daemon: checks, alert state, and the API",
	Long: `Run the daemon. It runs the checks and streams of the monitor file, keeps
alert state in SQLite, and serves the API to this machine over go-ipc
shared memory.

With --listen it also serves the API over TCP, for trays and CLIs on other
machines. Every TCP request must carry the token from --token-file (created
on first use; print it with 'beacon token'). Use --tls-cert and --tls-key, or
a private network such as WireGuard or Tailscale, for traffic that leaves
the machine.

SIGHUP reloads the monitor file.

The daemon follows its own binary. When a new one is in place, as after
'brew upgrade', the daemon checks that it starts and restarts on it in
place: the same PID, the same state, and the TCP socket stays open. Trays
and 'beacon watch' follow it with no gap.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := daemonFlags
		if f.preflight {
			// The daemon runs this before it restarts on this binary.
			return daemon.CheckTLS(f.tlsCert, f.tlsKey)
		}
		opts := daemon.Options{ConfigPath: f.config, StatePath: f.state, IPCName: f.ipcName, Listen: f.listen, TLSCert: f.tlsCert, TLSKey: f.tlsKey, UpgradePoll: f.upgradePoll}
		if running, err := os.Executable(); err != nil {
			slog.Error("cannot find the running binary; an upgrade needs a restart of the daemon", "err", err)
		} else if exe, err := install.StableExe(running, os.Args[0]); err != nil {
			slog.Error("cannot resolve the binary path; an upgrade needs a restart of the daemon", "binary", running, "err", err)
		} else {
			opts.Exe, opts.Running, opts.Args = exe, running, os.Args[1:]
		}
		if f.listen != "" {
			tf := conn.tokenFile
			if tf == "" {
				tf = paths.TokenFile()
			}
			tok, created, err := daemon.LoadOrCreateToken(tf)
			if err != nil {
				return err
			}
			if created {
				slog.Info("created a token for TCP clients; copy it to the other machine", "file", tf)
			}
			opts.Token = tok
		}
		d, err := daemon.New(opts)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		go func() {
			for range hup {
				if err := d.Reload(); err != nil {
					slog.Error("reload failed; the old config stays", "err", err)
				}
			}
		}()
		return d.Run(ctx)
	},
}

func init() {
	fl := daemonCmd.Flags()
	fl.StringVar(&daemonFlags.config, "config", paths.ConfigFile(), "monitor file")
	fl.StringVar(&daemonFlags.state, "state", paths.StateFile(), "state database")
	fl.StringVar(&daemonFlags.ipcName, "ipc", paths.IPCName(), "go-ipc name that local clients dial")
	fl.StringVar(&daemonFlags.listen, "listen", "", "also serve over TCP at this address, such as :7777")
	fl.StringVar(&daemonFlags.tlsCert, "tls-cert", "", "TLS certificate for --listen")
	fl.StringVar(&daemonFlags.tlsKey, "tls-key", "", "TLS key for --listen")
	fl.BoolVar(&daemonFlags.preflight, strings.TrimPrefix(daemon.PreflightFlag, "--"), false, "check the arguments and exit")
	fl.DurationVar(&daemonFlags.upgradePoll, "upgrade-poll", daemon.UpgradePoll, "wait between two looks at the binary")
	_ = fl.MarkHidden("preflight")
	_ = fl.MarkHidden("upgrade-poll")
	rootCmd.AddCommand(daemonCmd)
}

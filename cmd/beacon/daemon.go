package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/daemon"
	"github.com/wow-look-at-my/tray-tool/internal/paths"
)

var daemonFlags struct {
	config  string
	state   string
	ipcName string
	listen  string
	tlsCert string
	tlsKey  string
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

SIGHUP reloads the monitor file.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := daemonFlags
		opts := daemon.Options{ConfigPath: f.config, StatePath: f.state, IPCName: f.ipcName, Listen: f.listen, TLSCert: f.tlsCert, TLSKey: f.tlsKey}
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
	rootCmd.AddCommand(daemonCmd)
}

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
	"github.com/wow-look-at-my/tray-tool/internal/notify"
	"github.com/wow-look-at-my/tray-tool/internal/paths"
	"github.com/wow-look-at-my/tray-tool/internal/tray"
)

var trayCmd = &cobra.Command{
	Use:   "tray",
	Short: "Show the tray icon and desktop notifications for a daemon",
	Long: `Show the tray icon and desktop notifications for a daemon.

The tray follows the daemon's event stream. Point several trays at one
daemon (--server http://host:7777 --token-file ...) and they share one
state: an ack on the laptop retracts the notification on the desktop.

Linux needs a StatusNotifierItem host. On GNOME that is the AppIndicator
extension. On macOS the menu bar item runs through the system osascript.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		release, err := tray.Lock(filepath.Join(filepath.Dir(paths.Socket()), fmt.Sprintf("beacon-tray-%d.lock", os.Getuid())))
		if err != nil {
			return err
		}
		defer release()
		c, err := newClient()
		if err != nil {
			return err
		}
		n, err := notify.New()
		if err != nil {
			return err
		}
		defer n.Close()
		slog.Info("tray starting", "daemon", c.Name, "notifications", n.Describe())
		if err := tray.CheckHost(); err != nil {
			slog.Error("the tray icon cannot show; notifications still work", "err", err)
			_ = n.Show(alert.Alert{ID: "beacon/tray/host", Title: "beacon: no tray icon", Body: err.Error(), Severity: alert.Banner})
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		go func() {
			<-ctx.Done()
			tray.Quit()
		}()
		return tray.RunUI(func(ui tray.UI) {
			tray.New(c, n, ui, tray.Quit).Run(ctx)
		})
	},
}

func init() { rootCmd.AddCommand(trayCmd) }

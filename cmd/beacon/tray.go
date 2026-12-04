// tray.go holds replaceWait.

package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/notify"
	"github.com/wow-look-at-my/beacon/internal/paths"
	"github.com/wow-look-at-my/beacon/internal/tray"
)

var trayCmd = &cobra.Command{
	Use:   "tray",
	Short: "Show the tray icon and desktop notifications for a daemon",
	Long: `Show the tray icon and desktop notifications for a daemon.

The tray follows the daemon's event stream. Point several trays at one
daemon (--server http://host:7777 --token-file ...) and they share one
state: an ack on the laptop retracts the notification on the desktop.

Linux needs a StatusNotifierItem host. On GNOME that is the AppIndicator
extension. On macOS the icon is a native menu bar item.

--notifier picks how an alert shows. "own" is cards that beacon draws
itself, in the top right corner of an X display: each card is one window
of exactly its own size, with a bar for work that runs and a button for
each choice. "system" is the notifications of the desktop. "auto" is own
on Linux when an X display answers, and system elsewhere.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		lock := tray.Lock
		if trayReplace {
			lock = func(path string) (func(), error) { return tray.Take(path, replaceWait) }
		}
		release, err := lock(paths.TrayLock())
		if err != nil {
			return err
		}
		defer release()
		c, err := newClient()
		if err != nil {
			return err
		}
		kind := trayNotifier
		if kind == "" {
			kind = os.Getenv("BEACON_NOTIFIER")
		}
		n, err := notify.New(kind)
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

var (
	trayNotifier string
	trayReplace  bool
)

// replaceWait is how long --replace waits for the running tray to stop.
const replaceWait = 10 * time.Second

func init() {
	trayCmd.Flags().BoolVar(&trayReplace, "replace", false, "stop a tray that already runs and take its place")
	trayCmd.Flags().StringVar(&trayNotifier, "notifier", "", "how an alert shows: auto, own or system (env BEACON_NOTIFIER; default auto)")
	rootCmd.AddCommand(trayCmd)
}

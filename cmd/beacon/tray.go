// tray.go holds replaceWait.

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
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/notify"
	"github.com/wow-look-at-my/beacon/internal/paths"
	"github.com/wow-look-at-my/beacon/internal/selfupdate"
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
itself, in the top right corner of the screen: each card is one window
of exactly its own size, with a bar for work that runs and a button for
each choice. Linux draws them on an X display, macOS in its own panels.
"system" is the notifications of the desktop. "auto" is own where beacon
can draw the cards, and system elsewhere.

The tray follows its own binary. When a new one is in place, as after
'brew upgrade', the tray checks that it starts and restarts on it in
place. The notifications on screen close and show again.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if trayPreflight {
			// The tray runs this before it restarts on this binary.
			return nil
		}
		handoff, resumed := tray.TakeHandoff()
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
		w, err := selfupdate.Self()
		if err != nil {
			slog.Error("the tray cannot follow its binary; an upgrade needs a restart of the tray", "err", err)
		}
		return tray.RunUI(func(ui tray.UI) {
			t := tray.New(c, n, ui, tray.Quit)
			if resumed {
				t.Resume(handoff)
			}
			if w != nil {
				go func() {
					if err := t.FollowBinary(ctx, w, trayUpgradePoll, os.Args[1:], syscall.Exec); err != nil {
						slog.Error("the tray cannot restart on the new binary; it keeps the version that runs", "err", err)
						_ = n.Show(alert.Alert{ID: "beacon/tray/exec", Title: "beacon: the tray cannot restart on the new binary", Body: err.Error(), Severity: alert.Banner})
					}
				}()
			}
			t.Run(ctx)
		})
	},
}

var (
	trayNotifier    string
	trayReplace     bool
	trayPreflight   bool
	trayUpgradePoll time.Duration
)

// replaceWait is how long --replace waits for the running tray to stop.
const replaceWait = 10 * time.Second

func init() {
	trayCmd.Flags().BoolVar(&trayReplace, "replace", false, "stop a tray that already runs and take its place")
	trayCmd.Flags().StringVar(&trayNotifier, "notifier", "", "how an alert shows: auto, own or system (env BEACON_NOTIFIER; default auto)")
	trayCmd.Flags().BoolVar(&trayPreflight, strings.TrimPrefix(selfupdate.PreflightFlag, "--"), false, "check the arguments and exit")
	trayCmd.Flags().DurationVar(&trayUpgradePoll, "upgrade-poll", selfupdate.Poll, "wait between two looks at the binary")
	_ = trayCmd.Flags().MarkHidden("preflight")
	_ = trayCmd.Flags().MarkHidden("upgrade-poll")
	rootCmd.AddCommand(trayCmd)
}

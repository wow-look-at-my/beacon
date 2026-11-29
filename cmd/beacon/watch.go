package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/alert"
)

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Print alert events as they happen, one line each",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = c.Events(ctx, func(name string, data []byte) {
			ts := time.Now().Format(time.TimeOnly)
			switch name {
			case "snapshot", "pause":
				printf(cmd, "%s %s %s\n", ts, name, data)
				return
			}
			var ev alert.Event
			if json.Unmarshal(data, &ev) != nil {
				printf(cmd, "%s %s %s\n", ts, name, data)
				return
			}
			printf(cmd, "%s %-7s %-8s %-6s %s  %s\n", ts, ev.Kind, ev.Alert.State, ev.Alert.Severity, ev.Alert.ID, ev.Alert.Title)
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	},
}

func init() { rootCmd.AddCommand(watchCmd) }

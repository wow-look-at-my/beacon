package main

import (
	"time"

	"github.com/spf13/cobra"
)

var pauseCmd = &cobra.Command{
	Use:   "pause [duration|off]",
	Short: "Hold back every pop for a while (default 1h); 'off' resumes",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		d := "1h"
		if len(args) == 1 {
			d = args[0]
		}
		if d == "off" {
			d = "0"
		}
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		st, err := c.Pause(ctx, d)
		if err != nil {
			return err
		}
		if st.PausedUntil.IsZero() {
			printf(cmd, "notifications resumed\n")
			return nil
		}
		printf(cmd, "notifications paused until %s\n", st.PausedUntil.Local().Format(time.DateTime))
		return nil
	},
}

func init() { rootCmd.AddCommand(pauseCmd) }

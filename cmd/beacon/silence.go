package main

import (
	"time"

	"github.com/spf13/cobra"
)

var silenceFor string

var silenceCmd = &cobra.Command{
	Use:   "silence <alert>",
	Short: "Hold back pops of an alert for a while",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Silence(ctx, args[0], silenceFor)
		if err != nil {
			return err
		}
		printf(cmd, "%s silenced until %s\n", a.ID, a.SilencedUntil.Local().Format(time.DateTime))
		return nil
	},
}

func init() {
	silenceCmd.Flags().StringVar(&silenceFor, "for", "1h", "how long")
	rootCmd.AddCommand(silenceCmd)
}

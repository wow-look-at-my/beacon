package main

import (
	"github.com/spf13/cobra"
)

var unsilenceCmd = &cobra.Command{
	Use:   "unsilence <alert>",
	Short: "End the silence on an alert",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Unsilence(ctx, args[0])
		if err != nil {
			return err
		}
		printf(cmd, "%s %s\n", a.ID, a.State)
		return nil
	},
}

func init() { rootCmd.AddCommand(unsilenceCmd) }

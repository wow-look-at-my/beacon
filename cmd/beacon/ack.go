package main

import (
	"github.com/spf13/cobra"
)

var ackCmd = &cobra.Command{
	Use:   "ack <alert>",
	Short: "Ack an alert (by ID, unique prefix or unique substring)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Ack(ctx, args[0])
		if err != nil {
			return err
		}
		printf(cmd, "%s %s\n", a.ID, a.State)
		return nil
	},
}

func init() { rootCmd.AddCommand(ackCmd) }

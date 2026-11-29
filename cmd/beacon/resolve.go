package main

import (
	"github.com/spf13/cobra"
)

var resolveCmd = &cobra.Command{
	Use:   "resolve <alert>",
	Short: "Resolve an alert by hand; a check fires it again if the condition holds",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Resolve(ctx, args[0])
		if err != nil {
			return err
		}
		printf(cmd, "%s %s\n", a.ID, a.State)
		return nil
	},
}

func init() { rootCmd.AddCommand(resolveCmd) }

package main

import (
	"github.com/spf13/cobra"
)

var reloadCmd = &cobra.Command{
	Use:   "reload",
	Short: "Make the daemon read its monitor file again",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		if err := c.Reload(ctx); err != nil {
			return err
		}
		printf(cmd, "reloaded\n")
		return nil
	},
}

func init() { rootCmd.AddCommand(reloadCmd) }

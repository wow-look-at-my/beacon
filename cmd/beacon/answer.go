package main

import (
	"github.com/spf13/cobra"
)

var answerCmd = &cobra.Command{
	Use:   "answer <alert> <choice>",
	Short: "Pick one of an alert's choices; the alert resolves",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Answer(ctx, args[0], args[1])
		if err != nil {
			return err
		}
		printf(cmd, "%s %s %s\n", a.ID, a.State, a.Answer)
		return nil
	},
}

func init() { rootCmd.AddCommand(answerCmd) }

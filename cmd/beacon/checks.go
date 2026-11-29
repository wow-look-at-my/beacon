package main

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var checksCmd = &cobra.Command{
	Use:   "checks",
	Short: "Show the status of each check and stream",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		sts, err := c.Checks(ctx)
		if err != nil {
			return err
		}
		if len(sts) == 0 {
			printf(cmd, "no checks or streams are configured\n")
			return nil
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tKIND\tLAST RUN\tLAST OK\tACTIVE\tFAILURES\tERROR")
		for _, s := range sts {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\t%s\n", s.Name, s.Kind, ago(s.LastRun), ago(s.LastOK), s.Active, s.Failures, s.LastErr)
		}
		return w.Flush()
	},
}

func init() { rootCmd.AddCommand(checksCmd) }

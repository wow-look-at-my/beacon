package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

var listFlags struct {
	all    bool
	asJSON bool
}

var listCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List alerts",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		st, err := c.State(ctx)
		if err != nil {
			return err
		}
		var show []alert.Alert
		for _, a := range st.Alerts {
			if listFlags.all || a.State != alert.Resolved {
				show = append(show, a)
			}
		}
		if listFlags.asJSON {
			if show == nil {
				show = []alert.Alert{}
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(show)
		}
		if !st.PausedUntil.IsZero() {
			printf(cmd, "notifications paused until %s\n", st.PausedUntil.Local().Format(time.DateTime))
		}
		if len(show) == 0 {
			printf(cmd, "no alerts\n")
			return nil
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATE\tSEVERITY\tSINCE\tTITLE")
		now := time.Now()
		for _, a := range show {
			state := string(a.State)
			if a.Silenced(now) {
				state += " (silenced)"
			}
			title := a.Title
			if len(a.Choices) > 0 {
				title += " [" + strings.Join(a.Choices, "|") + "]"
			}
			if a.Progress != nil {
				title += " [" + a.Progress.String() + "]"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.ID, state, a.Severity, ago(a.Since), title)
		}
		return w.Flush()
	},
}

func init() {
	listCmd.Flags().BoolVarP(&listFlags.all, "all", "a", false, "include resolved alerts")
	listCmd.Flags().BoolVar(&listFlags.asJSON, "json", false, "print JSON")
	rootCmd.AddCommand(listCmd)
}

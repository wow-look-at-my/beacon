package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/config"
	"github.com/wow-look-at-my/tray-tool/internal/paths"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Work with the monitor file",
}

var configExampleCmd = &cobra.Command{
	Use:   "example",
	Short: "Print a commented example monitor file",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := cmd.OutOrStdout().Write(config.Example)
		return err
	},
}

var configCheckCmd = &cobra.Command{
	Use:   "check [file]",
	Short: "Parse a monitor file and report what it defines",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		p := paths.ConfigFile()
		if len(args) == 1 {
			p = args[0]
		}
		c, err := config.Load(p)
		if err != nil {
			return err
		}
		printf(cmd, "%s: ok\n", p)
		for _, ch := range c.Checks {
			printf(cmd, "check  %-16s every %-6s %d alert rule(s)\n", ch.Name, ch.Every, len(ch.Rules))
		}
		for _, st := range c.Streams {
			printf(cmd, "stream %-16s %-12s %d alert rule(s)\n", st.Name, st.Decode, len(st.Rules))
		}
		hhmm := func(d time.Duration) string { return fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60) }
		for _, q := range c.Quiet {
			printf(cmd, "quiet  %s to %s, allow %v\n", hhmm(q.From), hhmm(q.To), q.Allow)
		}
		return nil
	},
}

var configPathCmd = &cobra.Command{
	Use:   "path",
	Short: "Print where beacon keeps its files",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, _ []string) {
		printf(cmd, "config  %s\nstate   %s\nipc     %s\ntoken   %s\n", paths.ConfigFile(), paths.StateFile(), paths.IPCName(), paths.TokenFile())
	},
}

func init() {
	configCmd.AddCommand(configExampleCmd, configCheckCmd, configPathCmd)
	rootCmd.AddCommand(configCmd)
}

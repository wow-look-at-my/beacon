package main

import (
	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/daemon"
	"github.com/wow-look-at-my/tray-tool/internal/paths"
)

var tokenCmd = &cobra.Command{
	Use:   "token",
	Short: "Print the token that TCP clients need, and create it if it is missing",
	Long: `Print the bearer token of 'beacon daemon --listen'. Copy it to the other
machine, for example into ~/.config/beacon/remote-token, and point the tray
there:

  beacon tray --server http://desktop:7777 --token-file ~/.config/beacon/remote-token`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		tf := conn.tokenFile
		if tf == "" {
			tf = paths.TokenFile()
		}
		tok, _, err := daemon.LoadOrCreateToken(tf)
		if err != nil {
			return err
		}
		printf(cmd, "%s\n", tok)
		return nil
	},
}

func init() { rootCmd.AddCommand(tokenCmd) }

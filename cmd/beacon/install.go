package main

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/install"
)

var installFlags struct {
	listen   string
	noDaemon bool
	noTray   bool
	print    bool
	noStart  bool
}

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "Start the daemon and the tray at login, and start them now",
	Long: `Start the daemon and the tray at login, and start them now.

Linux: a systemd user unit for the daemon, and an XDG autostart entry for
the tray. macOS: a LaunchAgent for each.

One machine runs the daemon; every machine runs a tray:

  desktop$ beacon install --listen :7777
  desktop$ beacon token
  laptop$  beacon install --no-daemon --server http://desktop:7777 --token-file ~/.config/beacon/remote-token`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if exe, err = install.StableExe(exe, os.Args[0]); err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		f := installFlags
		var daemonArgs, trayArgs []string
		if f.listen != "" {
			daemonArgs = append(daemonArgs, "--listen", f.listen)
		}
		if conn.server != "" {
			trayArgs = append(trayArgs, "--server", conn.server)
		}
		if conn.tokenFile != "" {
			abs, err := filepath.Abs(conn.tokenFile)
			if err != nil {
				return err
			}
			trayArgs = append(trayArgs, "--token-file", abs)
		}
		plan, err := install.Make(install.Options{
			OS: runtime.GOOS, Home: home, Exe: exe, Path: os.Getenv("PATH"),
			DaemonArgs: daemonArgs, TrayArgs: trayArgs,
			NoDaemon: f.noDaemon, NoTray: f.noTray,
		})
		if err != nil {
			return err
		}
		if f.print {
			for _, file := range plan.Files {
				printf(cmd, "==> %s\n%s\n", file.Path, file.Body)
			}
			for _, c := range plan.Commands {
				printf(cmd, "$ %v\n", c)
			}
			return nil
		}
		if err := plan.Write(); err != nil {
			return err
		}
		for _, file := range plan.Files {
			printf(cmd, "wrote %s\n", file.Path)
		}
		if f.noStart {
			return nil
		}
		return plan.Run(os.Stderr)
	},
}

func init() {
	fl := installCmd.Flags()
	fl.StringVar(&installFlags.listen, "listen", "", "make the daemon also serve TCP at this address, for other machines")
	fl.BoolVar(&installFlags.noDaemon, "no-daemon", false, "install only the tray (it follows --server)")
	fl.BoolVar(&installFlags.noTray, "no-tray", false, "install only the daemon")
	fl.BoolVar(&installFlags.print, "print", false, "print the files and commands; change nothing")
	fl.BoolVar(&installFlags.noStart, "no-start", false, "write the files but start nothing now")
	rootCmd.AddCommand(installCmd)
}

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/tray-tool/internal/client"
	"github.com/wow-look-at-my/tray-tool/internal/paths"
)

var rootCmd = &cobra.Command{
	Use:           "beacon",
	Short:         "Keyed desktop alerts: a daemon that runs checks, a tray icon, and a CLI",
	SilenceUsage:  true,
	SilenceErrors: true,
}

var conn struct {
	server    string
	token     string
	tokenFile string
}

func init() {
	pf := rootCmd.PersistentFlags()
	pf.StringVar(&conn.server, "server", "", "daemon address: unix:/path or http(s)://host:port (env BEACON_SERVER; default the local socket)")
	pf.StringVar(&conn.token, "token", "", "bearer token for a TCP daemon (env BEACON_TOKEN)")
	pf.StringVar(&conn.tokenFile, "token-file", "", "file that holds the bearer token for a TCP daemon")
}

func serverAddr() string {
	if conn.server != "" {
		return conn.server
	}
	if s := os.Getenv("BEACON_SERVER"); s != "" {
		return s
	}
	return "unix:" + paths.Socket()
}

func clientToken() (string, error) {
	if conn.token != "" {
		return conn.token, nil
	}
	if conn.tokenFile != "" {
		b, err := os.ReadFile(conn.tokenFile)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return os.Getenv("BEACON_TOKEN"), nil
}

func newClient() (*client.Client, error) {
	tok, err := clientToken()
	if err != nil {
		return nil, err
	}
	return client.New(serverAddr(), tok)
}

func reqCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t).Round(time.Second)
	if d < 0 {
		return "in " + (-d).String()
	}
	return d.String() + " ago"
}

func printf(cmd *cobra.Command, format string, a ...any) {
	fmt.Fprintf(cmd.OutOrStdout(), format, a...)
}

// emit.go holds keylessTTL.

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

var emitFlags struct {
	key      string
	source   string
	rule     string
	severity string
	body     string
	url      string
	ttl      time.Duration
	repeat   time.Duration
	show     time.Duration
	resolve  bool
}

// keylessTTL is the lifetime of an emit with no --key: a one-off message.
const keylessTTL = time.Hour

var emitCmd = &cobra.Command{
	Use:   "emit [title...]",
	Short: "Push an event from a script (a keyed replacement for notify-send)",
	Long: `Push an event to the daemon.

With --key, the event is a keyed alert: emitting the same key again updates
it instead of popping again, and --resolve clears it. Without --key, it is a
one-off message that expires after an hour.

  long-job && beacon emit --key backup --resolve || beacon emit --key backup --severity page "backup failed"`,
	RunE: func(cmd *cobra.Command, args []string) error {
		f := emitFlags
		title := strings.TrimSpace(strings.Join(args, " "))
		sev, err := alert.ParseSeverity(f.severity)
		if err != nil {
			return err
		}
		spec := alert.EmitSpec{
			Source: f.source, Rule: f.rule, Key: f.key, Severity: sev,
			Title: title, Body: f.body, URL: f.url, TTL: f.ttl, Repeat: f.repeat, Show: f.show, Resolve: f.resolve,
		}
		if f.show < 0 {
			return fmt.Errorf("--show is negative: %s", f.show)
		}
		if spec.Origin, err = os.Hostname(); err != nil {
			spec.Origin = ""
		}
		if spec.Key == "" {
			if f.resolve {
				return errors.New("--resolve needs --key")
			}
			spec.Key = randomKey()
			if spec.TTL == 0 {
				spec.TTL = keylessTTL
			}
		}
		if !f.resolve && title == "" {
			return errors.New("a title is required: beacon emit [flags] <title...>")
		}
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := reqCtx()
		defer cancel()
		a, err := c.Emit(ctx, spec)
		if err != nil {
			return err
		}
		printf(cmd, "%s %s\n", a.ID, a.State)
		return nil
	},
}

// randomKey names an alert that the caller gave no key.
func randomKey() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b)
}

func init() {
	fl := emitCmd.Flags()
	fl.StringVarP(&emitFlags.key, "key", "k", "", "alert key; the same key updates one alert")
	fl.StringVar(&emitFlags.source, "source", "emit", "source name, the first part of the alert ID")
	fl.StringVar(&emitFlags.rule, "rule", "event", "rule name, the middle part of the alert ID")
	fl.StringVarP(&emitFlags.severity, "severity", "s", "banner", "log, badge, banner or page")
	fl.StringVarP(&emitFlags.body, "body", "b", "", "notification body")
	fl.StringVarP(&emitFlags.url, "url", "u", "", "link that Open goes to")
	fl.DurationVar(&emitFlags.ttl, "ttl", 0, "resolve on its own after this long (default never; 1h without --key)")
	fl.DurationVar(&emitFlags.repeat, "repeat", 0, "pop again this often while unacked")
	fl.DurationVar(&emitFlags.show, "show", 0, "keep the notification on screen this long (default: a banner card goes after 10s, a page stays)")
	fl.BoolVar(&emitFlags.resolve, "resolve", false, "resolve the alert with this --key")
	rootCmd.AddCommand(emitCmd)
}

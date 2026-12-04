package main

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

var progressFlags struct {
	key      string
	source   string
	rule     string
	severity string
	value    string
	body     string
	url      string
	ttl      time.Duration
	done     bool
}

var progressCmd = &cobra.Command{
	Use:   "progress [title...]",
	Short: "Show work that runs, with a bar, until it is done",
<<<<<<< HEAD
	Long: `Show an item for work that runs. A tray shows it as a card with a bar, and
lists it apart from the alerts. It stays until --done. With --severity badge
it has no card and sits in the tray menu only.
=======
<<<<<<< HEAD
	Long: `Show an item for work that runs. A tray shows it as a card with a bar, and
lists it apart from the alerts. It stays until --done. With --severity badge
it has no card and sits in the tray menu only.
=======
	Long: `Show an item for work that runs. A tray lists it apart from the alerts,
with a bar, and it stays until --done.
>>>>>>> origin/master
>>>>>>> 9bf7c742b5ebd21a833a2bae40201aa2f1d77011

The first call needs a title. A later call with the same --key and no title
moves the bar and keeps the rest.

  beacon progress --key build --value 0/40 "Building the app"
  beacon progress --key build --value 12/40
  beacon progress --key build --value 80% --body "linking"
  beacon progress --key build --done

With no --value, the item shows work whose end is not known. Give --ttl on
each call, and the item goes away by itself when the calls stop.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		f := progressFlags
		if f.key == "" {
			return errors.New("--key is required: later calls find the item by it")
		}
		spec := alert.EmitSpec{Source: f.source, Rule: f.rule, Key: f.key, Resolve: f.done}
		if !f.done {
			sev, err := alert.ParseSeverity(f.severity)
			if err != nil {
				return err
			}
			p, err := alert.ParseProgress(f.value)
			if err != nil {
				return err
			}
			spec.Severity, spec.Progress = sev, &p
			spec.Title = strings.TrimSpace(strings.Join(args, " "))
			spec.Body, spec.URL, spec.TTL = f.body, f.url, f.ttl
			if spec.Origin, err = os.Hostname(); err != nil {
				spec.Origin = ""
			}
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
		if a.Progress != nil && !f.done {
			printf(cmd, "%s %s %s\n", a.ID, a.State, a.Progress)
			return nil
		}
		printf(cmd, "%s %s\n", a.ID, a.State)
		return nil
	},
}

func init() {
	fl := progressCmd.Flags()
	fl.StringVarP(&progressFlags.key, "key", "k", "", "item key; the same key updates one item")
	fl.StringVarP(&progressFlags.value, "value", "v", "", "how far the work is: a percent (40%) or a ratio (12/40)")
	fl.BoolVar(&progressFlags.done, "done", false, "the work is over: remove the item")
	fl.StringVar(&progressFlags.source, "source", "emit", "source name, the first part of the alert ID")
	fl.StringVar(&progressFlags.rule, "rule", "event", "rule name, the middle part of the alert ID")
<<<<<<< HEAD
	fl.StringVarP(&progressFlags.severity, "severity", "s", "banner", "log, badge, banner or page; badge shows no card")
=======
<<<<<<< HEAD
	fl.StringVarP(&progressFlags.severity, "severity", "s", "banner", "log, badge, banner or page; badge shows no card")
=======
	fl.StringVarP(&progressFlags.severity, "severity", "s", "badge", "log, badge, banner or page; badge shows no pop-up")
>>>>>>> origin/master
>>>>>>> 9bf7c742b5ebd21a833a2bae40201aa2f1d77011
	fl.StringVarP(&progressFlags.body, "body", "b", "", "a line under the title, such as the current step")
	fl.StringVarP(&progressFlags.url, "url", "u", "", "link that Open goes to")
	fl.DurationVar(&progressFlags.ttl, "ttl", 0, "remove the item when no call comes for this long (default never)")
	rootCmd.AddCommand(progressCmd)
}

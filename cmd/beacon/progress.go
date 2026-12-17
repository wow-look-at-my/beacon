// progress.go holds endedTTL.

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

// endedTTL is the lifetime of work that is over, when the caller gives no --ttl.
const endedTTL = time.Hour

var progressCmd = &cobra.Command{
	Use:   "progress [title...]",
	Short: "Show work that runs, with a bar, until it is done",
	Long: `Show an item for work that runs. A tray shows it as a card with a bar, and
lists it apart from the alerts. It stays until --done. With --severity badge
it has no card and sits in the tray menu only.

The first call needs a title. A later call with the same --key and no title
moves the bar and keeps the rest.

  beacon progress --key build --value 0/40 "Building the app"
  beacon progress --key build --value 12/40
  beacon progress --key build --value 80% --body "linking"
  beacon progress --key build --done

With no --value, the item shows work whose end is not known. Give --ttl on
each call, and the item goes away by itself when the calls stop.

--value ended says the work is over and keeps the item, to show a result. The
card goes dim, stays a short time and then goes. The item stays in the tray
menu, apart from the work that runs, for --ttl (default 1h).

  beacon progress --key build --value ended "Build stopped"

--value succeeded and --value failed do the same and say how the work ended.
The card is green or red. With plain ended it is grey.

  beacon progress --key build --value succeeded "Build finished"`,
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
			if p.Ended && spec.TTL == 0 {
				spec.TTL = endedTTL
			}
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
	fl.StringVarP(&progressFlags.value, "value", "v", "", "how far the work is: a percent (40%), a ratio (12/40), or ended, succeeded or failed")
	fl.BoolVar(&progressFlags.done, "done", false, "the work is over: remove the item")
	fl.StringVar(&progressFlags.source, "source", "emit", "source name, the first part of the alert ID")
	fl.StringVar(&progressFlags.rule, "rule", "event", "rule name, the middle part of the alert ID")
	fl.StringVarP(&progressFlags.severity, "severity", "s", "banner", "log, badge, banner or page; badge shows no card")
	fl.StringVarP(&progressFlags.body, "body", "b", "", "a line under the title, such as the current step")
	fl.StringVarP(&progressFlags.url, "url", "u", "", "link that Open goes to")
	fl.DurationVar(&progressFlags.ttl, "ttl", 0, "remove the item when no call comes for this long (default never; 1h for work that is over)")
	rootCmd.AddCommand(progressCmd)
}

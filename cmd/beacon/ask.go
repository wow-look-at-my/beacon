// ask.go holds exitNoAnswer.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
	"github.com/wow-look-at-my/beacon/internal/server"
)

// Exit statuses of ask that a script tells apart from a failure.
const (
	exitNoAnswer    = 2
	exitInterrupted = 130
)

// askReconnect is the fixed wait before ask follows the daemon again.
const askReconnect = 2 * time.Second

var askFlags struct {
	key      string
	source   string
	rule     string
	severity string
	body     string
	url      string
	choices  []string
	ttl      time.Duration
}

var askCmd = &cobra.Command{
	Use:   "ask [title...]",
	Short: "Push a question, wait, and print the choice a person picks",
	Long: `Push an alert that carries choices, and wait for it to end.

Every tray shows the choices. A pick on any machine resolves the alert, and
ask prints the pick on stdout.

  answer=$(beacon ask --key deploy --choice Yes --choice No "Deploy to production?")

Exit status 0 is an answer. Status 2 is an alert that ended with no answer:
it expired, or somebody resolved it. A signal resolves the alert and exits
with status 130.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		f := askFlags
		title := strings.TrimSpace(strings.Join(args, " "))
		if title == "" {
			return errors.New("a title is required: beacon ask [flags] <title...>")
		}
		sev, err := alert.ParseSeverity(f.severity)
		if err != nil {
			return err
		}
		spec := alert.EmitSpec{
			Source: f.source, Rule: f.rule, Key: f.key, Severity: sev,
			Title: title, Body: f.body, URL: f.url, TTL: f.ttl, Choices: f.choices,
		}
		if spec.Origin, err = os.Hostname(); err != nil {
			spec.Origin = ""
		}
		if spec.Key == "" {
			spec.Key = randomKey()
		}
		c, err := newClient()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		q := &question{c: c, spec: spec, log: cmd.ErrOrStderr()}
		a, err := q.wait(ctx)
		if ctx.Err() != nil {
			q.withdraw()
			return &exitError{code: exitInterrupted}
		}
		if err != nil {
			return err
		}
		if a.Answer == "" {
			return &exitError{code: exitNoAnswer, msg: "the alert resolved with no answer"}
		}
		printf(cmd, "%s\n", a.Answer)
		return nil
	},
}

// question is one alert that ask pushed and now follows.
type question struct {
	c    *client.Client
	spec alert.EmitSpec
	log  io.Writer
	// sent is the alert as the daemon stored it. It is nil before the push.
	sent *alert.Alert
}

// mine reports whether a is the alert this question pushed. A later alert
// with the same key has a different Since.
func (q *question) mine(a alert.Alert) bool {
	return q.sent != nil && a.ID == q.sent.ID && a.Since.Equal(q.sent.Since)
}

// ended reads a snapshot. It returns the alert when the question is over.
func (q *question) ended(alerts []alert.Alert) *alert.Alert {
	for _, a := range alerts {
		if !q.mine(a) {
			continue
		}
		if a.State == alert.Resolved {
			return &a
		}
		return nil
	}
	return &alert.Alert{ID: q.sent.ID}
}

// wait pushes the alert after the stream opens, so no event is lost. It
// returns the alert as it ended. A stream that drops after the push is
// followed again, forever.
func (q *question) wait(ctx context.Context) (alert.Alert, error) {
	for {
		var done *alert.Alert
		var pushErr error
		streamCtx, cancel := context.WithCancel(ctx)
		err := q.c.Events(streamCtx, func(name string, data []byte) {
			if done != nil || pushErr != nil {
				return
			}
			switch name {
			case "snapshot":
				if q.sent == nil {
					pushErr = q.push()
					break
				}
				var st server.State
				if json.Unmarshal(data, &st) == nil {
					done = q.ended(st.Alerts)
				}
			case "pause":
			default:
				var ev alert.Event
				if json.Unmarshal(data, &ev) != nil || !q.mine(ev.Alert) {
					return
				}
				if ev.Kind == alert.EvResolve || ev.Kind == alert.EvRemove {
					done = &ev.Alert
				}
			}
			if done != nil || pushErr != nil {
				cancel()
			}
		})
		cancel()
		switch {
		case pushErr != nil:
			return alert.Alert{}, pushErr
		case done != nil:
			return *done, nil
		case ctx.Err() != nil:
			return alert.Alert{}, ctx.Err()
		case q.sent == nil:
			return alert.Alert{}, err
		}
		fmt.Fprintf(q.log, "beacon: lost the daemon (%v); retrying every %s\n", err, askReconnect)
		select {
		case <-ctx.Done():
			return alert.Alert{}, ctx.Err()
		case <-time.After(askReconnect):
		}
	}
}

func (q *question) push() error {
	ctx, cancel := reqCtx()
	defer cancel()
	a, err := q.c.Emit(ctx, q.spec)
	if err != nil {
		return err
	}
	q.sent = &a
	return nil
}

// withdraw resolves the alert, so no tray keeps a question nobody waits for.
func (q *question) withdraw() {
	if q.sent == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := q.c.Emit(ctx, alert.EmitSpec{Source: q.spec.Source, Rule: q.spec.Rule, Key: q.spec.Key, Resolve: true})
	var ce *client.Error
	if err == nil || (errors.As(err, &ce) && ce.Status == http.StatusNotFound) {
		return
	}
	fmt.Fprintf(q.log, "beacon: could not resolve %s: %v\n", q.sent.ID, err)
}

func init() {
	fl := askCmd.Flags()
	fl.StringVarP(&askFlags.key, "key", "k", "", "alert key (default a generated one)")
	fl.StringArrayVarP(&askFlags.choices, "choice", "c", nil, "an answer to offer; repeat for each one")
	fl.StringVar(&askFlags.source, "source", "emit", "source name, the first part of the alert ID")
	fl.StringVar(&askFlags.rule, "rule", "event", "rule name, the middle part of the alert ID")
	fl.StringVarP(&askFlags.severity, "severity", "s", "page", "log, badge, banner or page")
	fl.StringVarP(&askFlags.body, "body", "b", "", "notification body")
	fl.StringVarP(&askFlags.url, "url", "u", "", "link that Open goes to")
	fl.DurationVar(&askFlags.ttl, "ttl", 0, "give up after this long (default never)")
	rootCmd.AddCommand(askCmd)
}

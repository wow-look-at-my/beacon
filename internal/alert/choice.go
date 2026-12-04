// choice.go holds ErrBadChoice.

package alert

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wow-look-at-my/go-containers/set"
)

// ErrBadChoice is returned for a choice list or an answer the engine rejects.
var ErrBadChoice = errors.New("bad choice")

// checkChoices rejects an empty choice and a choice that appears twice.
func checkChoices(choices []string) error {
	seen := set.New[string]()
	for _, c := range choices {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("%w: a choice is empty", ErrBadChoice)
		}
		if seen.Contains(c) {
			return fmt.Errorf("%w: %q appears twice", ErrBadChoice, c)
		}
		seen.Add(c)
	}
	return nil
}

// Answer records the choice a person picked and resolves the alert. The
// resolve event carries the answer to every client.
func (e *Engine) Answer(id, choice string, now time.Time) (Alert, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.live(id)
	if err != nil {
		return Alert{}, err
	}
	if len(a.Choices) == 0 {
		return Alert{}, fmt.Errorf("%w: %s takes no answer", ErrBadChoice, id)
	}
	if !slices.Contains(a.Choices, choice) {
		return Alert{}, fmt.Errorf("%w: %q is not one of %s", ErrBadChoice, choice, strings.Join(a.Choices, ", "))
	}
	a.Answer = choice
	e.resolve(a, now, "answered: "+choice)
	return *a, nil
}

// progress.go holds Progress.

package alert

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Progress says how far a piece of work is. A zero Total means the end is
// not known. Ended means the work is over. Result says how it ended: empty
// when nobody said, else Succeeded or Failed.
type Progress struct {
	Done   int64  `json:"done"`
	Total  int64  `json:"total,omitempty"`
	Ended  bool   `json:"ended,omitempty"`
	Result string `json:"result,omitempty"`
}

// EndedValue is the progress value of work that is over, with no result given.
const EndedValue = "ended"

// The results of work that is over. Each is also a progress value.
const (
	Succeeded = "succeeded"
	Failed    = "failed"
)

// Runs reports whether the alert is work that still runs.
func (a *Alert) Runs() bool { return a.Progress != nil && !a.Progress.Ended }

// Ended reports whether the alert is work that is over.
func (a *Alert) Ended() bool { return a.Progress != nil && a.Progress.Ended }

// NoteProgress is the note of an update that moved the progress and changed nothing else.
const NoteProgress = "progress"

// ErrBadProgress is returned for a progress value the engine rejects.
var ErrBadProgress = errors.New("bad progress")

func (p Progress) check() error {
	if p.Done < 0 || p.Total < 0 || (p.Total > 0 && p.Done > p.Total) {
		return fmt.Errorf("%w: %d of %d", ErrBadProgress, p.Done, p.Total)
	}
	switch {
	case p.Result == "":
	case !p.Ended:
		return fmt.Errorf("%w: result %q on work that is not over", ErrBadProgress, p.Result)
	case p.Result != Succeeded && p.Result != Failed:
		return fmt.Errorf("%w: result %q (want %s or %s)", ErrBadProgress, p.Result, Succeeded, Failed)
	}
	return nil
}

// Percent returns the whole percent that is done. It reports false when the
// end is not known.
func (p Progress) Percent() (int, bool) {
	if p.Total <= 0 || p.Ended {
		return 0, false
	}
	return int(p.Done * 100 / p.Total), true
}

func (p Progress) String() string {
	pct, ok := p.Percent()
	switch {
	case p.Ended && p.Result != "":
		return p.Result
	case p.Ended:
		return EndedValue
	case !ok:
		return "in progress"
	case p.Total == 100:
		return strconv.Itoa(pct) + "%"
	}
	return fmt.Sprintf("%d/%d (%d%%)", p.Done, p.Total, pct)
}

// ParseProgress reads "40%", "3/10", "ended", "succeeded" or "failed". An
// empty string is work with no known end.
func ParseProgress(s string) (Progress, error) {
	s = strings.TrimSpace(s)
	var p Progress
	var err error
	done, total, isRatio := strings.Cut(s, "/")
	switch {
	case s == "":
		return p, nil
	case strings.EqualFold(s, EndedValue):
		return Progress{Ended: true}, nil
	case strings.EqualFold(s, Succeeded), strings.EqualFold(s, Failed):
		return Progress{Ended: true, Result: strings.ToLower(s)}, nil
	case isRatio:
		if p.Done, err = strconv.ParseInt(strings.TrimSpace(done), 10, 64); err == nil {
			p.Total, err = strconv.ParseInt(strings.TrimSpace(total), 10, 64)
		}
		if err == nil && p.Total == 0 {
			err = errors.New("the total is zero")
		}
	default:
		p.Total = 100
		p.Done, err = strconv.ParseInt(strings.TrimSuffix(s, "%"), 10, 64)
	}
	if err == nil {
		err = p.check()
	}
	if err != nil {
		return Progress{}, fmt.Errorf("%w: %q (want a percent such as 40%%, a ratio such as 3/10, or %s, %s or %s)", ErrBadProgress, s, EndedValue, Succeeded, Failed)
	}
	return p, nil
}

// NoteEnded is the note of an update that says the work is over.
const NoteEnded = "ended"

// progressNote is the note of an update that moved the progress of a.
func progressNote(a *Alert) string {
	if a.Ended() {
		return NoteEnded
	}
	return NoteProgress
}

// setProgress copies p to the alert and reports whether the progress moved.
// Work that was over and runs again is due a new pop.
func setProgress(a *Alert, p *Progress) bool {
	if (a.Progress == nil) == (p == nil) && (p == nil || *a.Progress == *p) {
		return false
	}
	if a.Ended() && p != nil && !p.Ended {
		a.NotifiedAt = time.Time{}
	}
	a.Progress = nil
	if p != nil {
		v := *p
		a.Progress = &v
	}
	return true
}

// advance applies a push that has no title: it moves the progress of a live
// alert and keeps the rest. The caller holds the engine lock.
func (e *Engine) advance(id string, s EmitSpec, now time.Time) (Alert, error) {
	a, err := e.live(id)
	if err != nil {
		return Alert{}, fmt.Errorf("emit: a new alert needs a title: %w", err)
	}
	if s.TTL > 0 {
		a.ExpiresAt = now.Add(s.TTL)
	}
	note := NoteProgress
	if s.Body != "" && s.Body != a.Body {
		a.Body = s.Body
		note = "changed"
	}
	moved := setProgress(a, s.Progress)
	if moved && note == NoteProgress {
		note = progressNote(a)
	}
	if moved || note != NoteProgress {
		e.send(EvUpdate, a, now, note)
	}
	e.notifyIfDue(a, now)
	return *a, nil
}

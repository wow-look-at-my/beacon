// query.go holds Sort.

package alert

import (
	"fmt"
	"sort"
	"strings"
)

// Snapshot returns a copy of every alert in memory, loudest first.
func (e *Engine) Snapshot() []Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Alert, 0, len(e.alerts))
	for _, a := range e.alerts {
		out = append(out, *a)
	}
	Sort(out)
	return out
}

// Sort orders alerts: active before others, then loudest, then newest.
func Sort(as []Alert) {
	rank := func(s State) int {
		switch s {
		case Firing:
			return 0
		case Acked:
			return 1
		case Pending:
			return 2
		}
		return 3
	}
	sort.SliceStable(as, func(i, j int) bool {
		a, b := as[i], as[j]
		if rank(a.State) != rank(b.State) {
			return rank(a.State) < rank(b.State)
		}
		if a.Severity != b.Severity {
			return a.Severity > b.Severity
		}
		if !a.Since.Equal(b.Since) {
			return a.Since.After(b.Since)
		}
		return a.ID < b.ID
	})
}

// Find resolves a query to one alert ID: an exact ID first, then a unique
// prefix, then a unique substring. Resolved alerts match only by exact ID.
func (e *Engine) Find(q string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.alerts[q]; ok {
		return q, nil
	}
	for _, match := range []func(string) bool{
		func(id string) bool { return strings.HasPrefix(id, q) },
		func(id string) bool { return strings.Contains(id, q) },
	} {
		var hits []string
		for id, a := range e.alerts {
			if a.State != Resolved && match(id) {
				hits = append(hits, id)
			}
		}
		sort.Strings(hits)
		switch {
		case len(hits) == 1:
			return hits[0], nil
		case len(hits) > 1:
			return "", fmt.Errorf("%w: %q matches %d alerts: %s", ErrAmbiguous, q, len(hits), strings.Join(hits, ", "))
		}
	}
	return "", fmt.Errorf("%w: %q", ErrNotFound, q)
}

// runner.go holds Status.

package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/config"
)

// Status is what the runner knows about one source.
type Status struct {
	Name     string        `json:"name"`
	Kind     string        `json:"kind"`
	Running  bool          `json:"running"`
	LastRun  time.Time     `json:"last_run,omitzero"`
	LastOK   time.Time     `json:"last_ok,omitzero"`
	NextRun  time.Time     `json:"next_run,omitzero"`
	Duration time.Duration `json:"duration,omitempty"`
	Failures int           `json:"failures"`
	LastErr  string        `json:"last_error,omitempty"`
	Active   int           `json:"active"`
}

// StreamRestart is the fixed wait before a stream command starts again.
const StreamRestart = 5 * time.Second

// streamStable is how long a stream must run before an exit stops counting as a failure in a row.
const streamStable = time.Minute

// Runner owns the goroutines of one loaded config.
type Runner struct {
	eng *alert.Engine
	now func() time.Time

	mu     sync.Mutex
	status map[string]*Status
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New makes a runner that feeds eng. now is the clock.
func New(eng *alert.Engine, now func() time.Time) *Runner {
	return &Runner{eng: eng, now: now, status: map[string]*Status{}}
}

// Start stops the sources of the config and starts those of cfg.
func (r *Runner) Start(cfg *config.Config) {
	r.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.status = map[string]*Status{}
	for _, ch := range cfg.Checks {
		r.status[ch.Name] = &Status{Name: ch.Name, Kind: "check"}
	}
	for _, st := range cfg.Streams {
		r.status[st.Name] = &Status{Name: st.Name, Kind: "stream"}
	}
	r.mu.Unlock()
	for _, ch := range cfg.Checks {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.loopCheck(ctx, ch)
		}()
	}
	for _, st := range cfg.Streams {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.loopStream(ctx, st)
		}()
	}
}

// Stop ends every source and waits for them.
func (r *Runner) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.cancel = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
}

// Statuses returns a copy of each source's status, by name.
func (r *Runner) Statuses() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(r.status))
	for _, s := range r.status {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Runner) update(name string, f func(*Status)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.status[name]; ok {
		f(s)
	}
}

func healthRule() alert.Rule {
	return alert.Rule{Name: config.HealthRule, Severity: alert.Badge}
}

// failed counts one failure in a row. At the threshold the source raises
// its health alert. A single failure makes no noise.
func (r *Runner) failed(name string, threshold int, err error) {
	now := r.now()
	var n int
	r.update(name, func(s *Status) {
		s.Failures++
		s.LastErr = err.Error()
		n = s.Failures
	})
	slog.Error("source failed", "source", name, "in_a_row", n, "err", err)
	if n < threshold {
		return
	}
	r.eng.ObserveCheck(name, []alert.RuleResult{{Rule: healthRule(), Instances: []alert.Instance{{
		Key:   config.HealthRule,
		Title: name + " is failing",
		Body:  fmt.Sprintf("%d failures in a row: %s", n, tail(err.Error(), 300)),
	}}}}, now)
}

func (r *Runner) succeeded(name string, results []alert.RuleResult) {
	now := r.now()
	active := 0
	for _, rr := range results {
		active += len(rr.Instances)
	}
	r.update(name, func(s *Status) {
		s.Failures = 0
		s.LastErr = ""
		s.LastOK = now
		s.Active = active
	})
	results = append(results, alert.RuleResult{Rule: healthRule()})
	r.eng.ObserveCheck(name, results, now)
}

// RunCheck runs a check once and applies the result to the engine.
func (r *Runner) RunCheck(ctx context.Context, ch *config.Check) error {
	start := r.now()
	r.update(ch.Name, func(s *Status) { s.Running = true; s.LastRun = start })
	data, err := Exec(ctx, ch)
	r.update(ch.Name, func(s *Status) { s.Running = false; s.Duration = r.now().Sub(start) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var results []alert.RuleResult
	if err == nil {
		for _, rule := range ch.Rules {
			insts, evalErr := rule.Evaluate(data)
			if evalErr != nil {
				err = evalErr
				break
			}
			results = append(results, alert.RuleResult{Rule: rule.EngineRule(), Instances: insts})
		}
	}
	if err != nil {
		r.failed(ch.Name, ch.Failures, err)
		return err
	}
	r.succeeded(ch.Name, results)
	return nil
}

func (r *Runner) loopCheck(ctx context.Context, ch *config.Check) {
	t := time.NewTicker(ch.Every)
	defer t.Stop()
	for {
		_ = r.RunCheck(ctx, ch)
		r.update(ch.Name, func(s *Status) { s.NextRun = r.now().Add(ch.Every) })
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (r *Runner) loopStream(ctx context.Context, st *config.Stream) {
	for {
		start := r.now()
		err := r.RunStream(ctx, st)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = fmt.Errorf("command exited")
		}
		if r.now().Sub(start) >= streamStable {
			r.update(st.Name, func(s *Status) { s.Failures = 0 })
		}
		r.failed(st.Name, config.DefaultFailures, err)
		r.update(st.Name, func(s *Status) { s.NextRun = r.now().Add(StreamRestart) })
		select {
		case <-ctx.Done():
			return
		case <-time.After(StreamRestart):
		}
	}
}

// RunStream runs a stream command until it exits or ctx ends. Each line
// becomes one event per matching rule.
func (r *Runner) RunStream(ctx context.Context, st *config.Stream) error {
	cmdline, err := config.RenderCommand(st.Run)
	if err != nil {
		return fmt.Errorf("render command: %w", err)
	}
	cmd := shellCommand(ctx, cmdline)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &limitWriter{w: &stderr, n: 4096}
	if err := cmd.Start(); err != nil {
		return err
	}
	r.update(st.Name, func(s *Status) { s.Running = true; s.LastRun = r.now() })
	defer r.update(st.Name, func(s *Status) { s.Running = false })
	r.ReadStream(st, out)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("%w: %s", err, tail(stderr.String(), 300))
	}
	return nil
}

// ReadStream reads lines from out until EOF and applies each.
func (r *Runner) ReadStream(st *config.Stream, out io.Reader) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	healthy := false
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := r.StreamLine(st, line); err != nil {
			slog.Error("stream line skipped", "source", st.Name, "err", err)
			continue
		}
		if !healthy {
			healthy = true
			r.succeeded(st.Name, nil)
		}
	}
	if err := sc.Err(); err != nil {
		slog.Error("stream read failed", "source", st.Name, "err", err)
	}
}

// StreamLine applies one line of stream output.
func (r *Runner) StreamLine(st *config.Stream, line string) error {
	var item any = line
	if st.Decode == config.DecodeNDJSON {
		v, err := DecodeJSON([]byte(line))
		if err != nil {
			return err
		}
		item = v
	}
	now := r.now()
	for _, rule := range st.Rules {
		inst, ok, err := rule.Instance(item)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := r.eng.Emit(alert.EmitSpec{
			Source: st.Name, Rule: rule.Name, Key: inst.Key,
			Severity: rule.Severity, Title: inst.Title, Body: inst.Body, URL: inst.URL,
			TTL: rule.TTL, Repeat: rule.Repeat, Progress: inst.Progress,
		}, now); err != nil {
			return err
		}
	}
	return nil
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	n := len(p)
	if l.n <= 0 {
		return n, nil
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	l.n -= len(p)
	_, err := l.w.Write(p)
	return n, err
}

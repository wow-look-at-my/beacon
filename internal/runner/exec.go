// Package runner runs the checks and streams of a config and feeds what
// they find to the alert engine.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"

	"github.com/wow-look-at-my/tray-tool/internal/config"
)

// maxOutput caps how much stdout a check may print.
const maxOutput = 16 << 20

type capBuffer struct {
	bytes.Buffer
	over bool
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		b.over = true
		return 0, fmt.Errorf("output is over %d bytes", maxOutput)
	}
	return b.Buffer.Write(p)
}

func shellCommand(ctx context.Context, cmdline string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", cmdline)
	setProcessGroup(cmd)
	return cmd
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// Exec runs a check's command once and decodes its output.
func Exec(ctx context.Context, ch *config.Check) (any, error) {
	cmdline, err := config.RenderCommand(ch.Run)
	if err != nil {
		return nil, fmt.Errorf("render command: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, ch.Timeout)
	defer cancel()
	cmd := shellCommand(ctx, cmdline)
	var stdout capBuffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("timed out after %s", ch.Timeout)
	}
	if stdout.over {
		return nil, fmt.Errorf("stdout is over %d bytes", maxOutput)
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return nil, runErr
	}
	code := 0
	if exitErr != nil {
		code = exitErr.ExitCode()
	}
	if ch.Decode == config.DecodeExit {
		return map[string]any{"exit": int64(code), "stdout": stdout.String(), "stderr": stderr.String()}, nil
	}
	if code != 0 {
		return nil, fmt.Errorf("exit status %d: %s", code, tail(stderr.String(), 500))
	}
	if ch.Decode == config.DecodeLines {
		return Lines(stdout.String()), nil
	}
	return DecodeJSON(stdout.Bytes())
}

// Lines splits text into its non-blank lines.
func Lines(s string) []any {
	out := []any{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// DecodeJSON decodes a JSON document. A whole number that fits an int64
// decodes as int64, so a large ID renders exactly and compares as a number.
func DecodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode JSON output: %w", err)
	}
	if dec.More() {
		return nil, errors.New("decode JSON output: more than one JSON value; use a <stream> with decode=\"ndjson\" for one value per line")
	}
	return numbers(v), nil
}

func numbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = numbers(e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = numbers(e)
		}
		return x
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil && !math.IsInf(f, 0) {
			return f
		}
		return x.String()
	}
	return v
}

// eval.go holds RenderCommand.

package config

import (
	"fmt"
	"strings"

	apidsl "github.com/wow-look-at-my/api-dsl"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/go-containers/set"
)

var renderer = apidsl.NewRenderer()

func render(tmpl string, data any) (string, error) {
	if tmpl == "" {
		return "", nil
	}
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}
	s, err := renderer.Render(tmpl, data)
	if err != nil {
		return "", err
	}
	if s == apidsl.NoValue {
		s = ""
	}
	return strings.TrimSpace(s), nil
}

// RenderCommand renders a command template. The data holds env, the process
// environment.
func RenderCommand(tmpl string) (string, error) {
	return render(tmpl, map[string]any{"env": apidsl.EnvMap()})
}

// Items returns the values a rule iterates: the array at over=, or the
// document itself when over= is unset. A document that is an array gives its
// elements. A missing path gives no items. A path that holds something other
// than an array is an error.
func (r *Rule) Items(data any) ([]any, error) {
	if r.Over == "" {
		arr, ok := data.([]any)
		if !ok {
			return []any{data}, nil
		}
		if r.keyDefaulted {
			return nil, fmt.Errorf("alert %q: the document is an array, so key= is required", r.Name)
		}
		return arr, nil
	}
	v := apidsl.LookupPath(data, r.Over)
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []any:
		return x, nil
	}
	return nil, fmt.Errorf("alert %q: over=%q is a %T, not an array", r.Name, r.Over, v)
}

// Instance renders one item. ok is false when when= rejects the item.
func (r *Rule) Instance(item any) (inst alert.Instance, ok bool, err error) {
	if r.When != "" {
		w, err := render(r.When, item)
		if err != nil {
			return inst, false, fmt.Errorf("alert %q: when=: %w", r.Name, err)
		}
		if !apidsl.IsTruthy(w) {
			return inst, false, nil
		}
	}
	if inst.Key, err = render(r.Key, item); err != nil {
		return inst, false, fmt.Errorf("alert %q: key=: %w", r.Name, err)
	}
	if inst.Key == "" {
		return inst, false, fmt.Errorf("alert %q: key= rendered empty for item %v", r.Name, item)
	}
	if inst.Title, err = render(r.Title, item); err != nil {
		return inst, false, fmt.Errorf("alert %q: <title>: %w", r.Name, err)
	}
	if inst.Title == "" {
		inst.Title = inst.Key
	}
	if inst.Body, err = render(r.Body, item); err != nil {
		return inst, false, fmt.Errorf("alert %q: <body>: %w", r.Name, err)
	}
	if inst.URL, err = render(r.Open, item); err != nil {
		return inst, false, fmt.Errorf("alert %q: <open>: %w", r.Name, err)
	}
	if r.HasProgress {
		s, err := render(r.Progress, item)
		if err != nil {
			return inst, false, fmt.Errorf("alert %q: <progress>: %w", r.Name, err)
		}
		p, err := alert.ParseProgress(s)
		if err != nil {
			return inst, false, fmt.Errorf("alert %q: <progress>: %w", r.Name, err)
		}
		inst.Progress = &p
	}
	return inst, true, nil
}

// Evaluate gives the complete set of active instances for one document.
func (r *Rule) Evaluate(data any) ([]alert.Instance, error) {
	items, err := r.Items(data)
	if err != nil {
		return nil, err
	}
	var out []alert.Instance
	seen := set.New[string]()
	for _, it := range items {
		inst, ok, err := r.Instance(it)
		if err != nil {
			return nil, err
		}
		if !ok || seen.Contains(inst.Key) {
			continue
		}
		seen.Add(inst.Key)
		out = append(out, inst)
	}
	return out, nil
}

// EngineRule is the part of the rule that the engine needs.
func (r *Rule) EngineRule() alert.Rule {
	return alert.Rule{Name: r.Name, Severity: r.Severity, For: r.For, Repeat: r.Repeat}
}

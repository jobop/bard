// Package extension provides trusted, statically registered business hooks.
package extension

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/jobop/bard/internal/api"
)

// Context identifies the reporting node or the requesting consumer.
type Context struct{ Node, Namespace, Stage string }

type Report struct{ ID, Harness, Version, Description string }
type Reporter func(Context, Report, api.Metadata) error
type Processor func(Context, *View) error

type Factory[T any] func(json.RawMessage) (T, error)
type step[T any] struct {
	name string
	run  T
}

var reporters = map[string]Factory[Reporter]{}
var rowProcessors = map[string]bool{}
var processors = map[string]Factory[Processor]{}

// RegisterReporter and RegisterProcessor are for package initialization only.
func RegisterReporter(name string, f Factory[Reporter])   { register(reporters, name, f) }
func RegisterProcessor(name string, f Factory[Processor]) { register(processors, name, f) }

// RegisterRowProcessor opts in to independent per-session processing.
// Implementations may inspect, annotate or drop that session only.
func RegisterRowProcessor(name string, f Factory[Processor]) {
	RegisterProcessor(name, f)
	rowProcessors[name] = true
}

func register[T any](registry map[string]Factory[T], name string, f Factory[T]) {
	if f == nil || !api.Name.MatchString(name) || registry[name] != nil {
		panic("invalid or duplicate plugin: " + name)
	}
	registry[name] = f
}

func compile[T any](registry map[string]Factory[T], specs []api.Plugin) ([]step[T], error) {
	var chain []step[T]
	for _, spec := range specs {
		factory := registry[spec.Name]
		if factory == nil {
			return nil, fmt.Errorf("unknown plugin %q", spec.Name)
		}
		run, err := factory(spec.Options)
		if err != nil {
			return nil, fmt.Errorf("plugin %q: %w", spec.Name, err)
		}
		chain = append(chain, step[T]{spec.Name, run})
	}
	return chain, nil
}

// Never return a partially applied view or expose a plugin's panic payload.
func invoke(name string, fn func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("plugin %q panicked", name)
		}
	}()
	if err = fn(); err != nil {
		return fmt.Errorf("plugin %q: %w", name, err)
	}
	return nil
}

type Reports struct {
	ctx      Context
	defaults api.Metadata
	steps    []step[Reporter]
}

func NewReports(c api.Config) (Reports, error) {
	steps, err := compile(reporters, c.ReportPlugins)
	if err != nil {
		return Reports{}, err
	}
	r := Reports{Context{c.Node, c.Namespace, "report"}, maps.Clone(c.Metadata), steps}
	if !c.Metadata.Valid() {
		return Reports{}, fmt.Errorf("invalid default metadata")
	}
	for name, s := range c.Sessions {
		if !r.merge(s.Metadata).Valid() {
			return Reports{}, fmt.Errorf("invalid merged metadata for session %s", name)
		}
	}
	for name, s := range c.AutoPublish {
		if !r.merge(s.Metadata).Valid() {
			return Reports{}, fmt.Errorf("invalid merged metadata for source %s", name)
		}
	}
	return r, nil
}

func (r Reports) merge(local api.Metadata) api.Metadata {
	out := api.Metadata{}
	maps.Copy(out, r.defaults)
	maps.Copy(out, local)
	return out
}

func (r Reports) Apply(id string, m api.Meta) (api.Meta, error) {
	if len(r.defaults) == 0 && len(r.steps) == 0 {
		return m, nil
	}
	values := r.merge(m.Metadata)
	item := Report{id, m.Harness, m.Version, m.Description}
	for _, step := range r.steps {
		if err := invoke(step.name, func() error { return step.run(r.ctx, item, values) }); err != nil {
			return api.Meta{}, err
		}
	}
	if !values.Valid() {
		return api.Meta{}, fmt.Errorf("invalid report metadata for %s", id)
	}
	m.Metadata = maps.Clone(values)
	return m, nil
}

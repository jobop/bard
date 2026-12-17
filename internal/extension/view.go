package extension

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jobop/bard/internal/api"
)

// Session exposes presentation fields but no peer address, ACL or upload policy.
type Session struct {
	Harness     string
	Readable    bool
	Description string
	Metadata    api.Metadata
}

type View struct {
	Sessions map[string]Session
	Calls    map[string]api.Invocation
}

type Chain struct {
	ctx    Context
	steps  []step[Processor]
	policy string
}

func NewChain(stage string, specs []api.Plugin) (Chain, error) {
	steps, err := compile(processors, specs)
	if err != nil {
		return Chain{}, err
	}
	raw, err := json.Marshal(specs)
	if err != nil {
		return Chain{}, err
	}
	return Chain{ctx: Context{Stage: stage}, steps: steps, policy: api.Digest(raw)}, nil
}

// Version scopes conditional reads to the consumer, pipeline and source revision.
// Plugins must be deterministic for a fixed input and configuration.
func (p Chain) Version(node, namespace, base string) string {
	if len(p.steps) == 0 {
		return base
	}
	return api.Digest([]byte(p.ctx.Stage + "/" + node + "/" + namespace + "/" + p.policy + "/" + base))
}

func project(g api.Graph) View {
	v := View{Sessions: make(map[string]Session, len(g.Sessions)), Calls: make(map[string]api.Invocation, len(g.Calls))}
	for id, m := range g.Sessions {
		fields := api.Metadata{}
		maps.Copy(fields, m.Metadata)
		v.Sessions[id] = Session{m.Harness, m.Readable, m.Description, fields}
	}
	for key, c := range g.Calls {
		// Invocation links are derived from observed spans, never plugin input.
		c.ParentCalls = nil
		c.Resume = ""
		c.Handoff, c.HandoffSession = "", ""
		c.Prior = slices.Clone(c.Prior)
		c.Sources = slices.Clone(c.Sources)
		v.Calls[key] = c
	}
	return v
}

// Preserve the original causal order. Dropped sessions cannot survive as links.
func subset(before, after []string, sessions map[string]api.Meta) ([]string, error) {
	var out []string
	for _, id := range after {
		i := slices.Index(before, id)
		if i < 0 {
			return nil, fmt.Errorf("invalid upstream edit")
		}
		before = before[i+1:]
		if _, ok := sessions[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

func (v View) apply(g api.Graph) (api.Graph, error) {
	out := g
	out.Sessions = make(map[string]api.Meta, len(v.Sessions))
	out.Calls = make(map[string]api.Invocation, len(v.Calls))
	for id, s := range v.Sessions {
		m, ok := g.Sessions[id]
		if !ok || s.Harness != m.Harness || s.Readable != m.Readable || !api.ValidDescription(s.Description) || !s.Metadata.Valid() {
			return api.Graph{}, fmt.Errorf("invalid session edit")
		}
		if !m.Readable && (s.Description != "" || len(s.Metadata) != 0) {
			return api.Graph{}, fmt.Errorf("cannot annotate unreadable session")
		}
		m.Description = s.Description
		m.Metadata = maps.Clone(s.Metadata)
		out.Sessions[id] = m
	}
	for k, c := range v.Calls {
		orig, ok := g.Calls[k]
		if !ok || orig.UpstreamDisabled != c.UpstreamDisabled || orig.ExpiresAt != c.ExpiresAt || orig.Callee != c.Callee || c.Caller != "" && c.Caller != orig.Caller {
			return api.Graph{}, fmt.Errorf("invalid call edit")
		}
		if _, ok := out.Sessions[c.Callee]; !ok {
			continue
		}
		if _, ok := out.Sessions[c.Caller]; !ok {
			c.Caller = ""
		}
		var err error
		if c.Prior, err = subset(orig.Prior, c.Prior, out.Sessions); err != nil {
			return api.Graph{}, err
		}
		if c.Sources, err = subset(orig.Sources, c.Sources, out.Sessions); err != nil {
			return api.Graph{}, err
		}
		// Keep a visible invocation with zero remaining upstreams unambiguous.
		c.ParentCalls = orig.ParentCalls
		c.Resume = orig.Resume
		c.Handoff, c.HandoffSession = "", ""
		if slices.Contains(c.Sources, orig.HandoffSession) {
			c.Handoff, c.HandoffSession = orig.Handoff, orig.HandoffSession
		}
		out.Calls[k] = c
	}
	return out, nil
}

func (p Chain) Apply(node, namespace string, g api.Graph) (api.Graph, error) {
	ctx := p.ctx
	ctx.Node, ctx.Namespace = node, namespace
	for _, step := range p.steps {
		v := project(g)
		if err := invoke(step.name, func() error { return step.run(ctx, &v) }); err != nil {
			return api.Graph{}, err
		}
		var err error
		if g, err = v.apply(g); err != nil {
			return api.Graph{}, fmt.Errorf("plugin %q: %w", step.name, err)
		}
	}
	return g, nil
}

// RowLocal reports whether every configured operation is independent of
// other sessions. Arbitrary processors still receive the original whole view.
func (p Chain) RowLocal() bool {
	for _, s := range p.steps {
		if !rowProcessors[s.name] {
			return false
		}
	}
	return true
}

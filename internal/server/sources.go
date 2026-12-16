package server

import (
	"slices"

	"github.com/jobop/bard/internal/api"
)

// A linked publication is evidence of delivery, not a delegation or a grant.
// A Span Link is evidence only inside the consumer's own trace.
func joinSources(g *api.Graph, events map[string]api.Observation, deps dependencies) {
	for openKey, e := range events {
		key := openKey
		if e.Kind != "open" || len(e.Sources) == 0 {
			continue
		}
		c := api.Invocation{Callee: e.Session, UpstreamDisabled: e.UpstreamDisabled}
		if e.Parent != "" {
			key = e.Trace + "/" + e.Parent
			c = g.Calls[key]
			if c.Callee != e.Session {
				continue
			}
		} else if _, already := g.Calls[key]; already {
			continue
		}
		var resumeOpen, resumeCall string
		ambiguous := false
		for _, ref := range e.Sources {
			p := events[ref]
			root := events[p.Trace+"/"+p.Parent]
			if p.Trace != e.Trace || p.Kind != "publish" || root.Kind != "open" || root.Session != p.Session || root.Harness != p.Harness || root.Span == e.Span {
				continue
			}
			if p.Session == e.Session {
				// A publication can resume a different activation of the same session.
				if e.Harness != root.Harness || e.UpstreamDisabled || root.UpstreamDisabled || c.Resume != "" {
					continue
				}
				previous := p.Trace + "/" + p.Parent
				if resumeOpen != "" && previous != resumeOpen {
					ambiguous = true
				}
				resumeOpen, resumeCall = previous, previous
				if root.Parent != "" {
					resumeCall = p.Trace + "/" + root.Parent
				}
				continue
			}
			deps[openKey] = append(deps[openKey], p.Trace+"/"+p.Parent)
			if !slices.Contains(c.Sources, p.Session) {
				c.Sources = append(c.Sources, p.Session)
			}
		}
		// Never choose a branch by declaration order. An ordinary source
		// link may not repair a rejected typed continuation either.
		if resumeOpen != "" && !ambiguous && events[key].Resume == "" {
			c.Resume = resumeCall
			deps[openKey] = append(deps[openKey], resumeOpen)
		}
		if len(c.Sources) > 0 || c.Resume != "" {
			if g.Calls == nil {
				g.Calls = map[string]api.Invocation{}
			}
			g.Calls[key] = c
		}
	}
}

package api

import (
	"fmt"
	"strings"
)

// SelectUpstream limits recall to an activation and its causal predecessors.
func SelectUpstream(g Graph, q Query, node string, load func(string) error) (Graph, error) {
	if q.Invocation == "" {
		for k, c := range g.Calls {
			if c.Callee == q.Current {
				if q.Invocation != "" {
					return Graph{}, fmt.Errorf("multiple invocations: specify TRACE/SPAN from topology")
				}
				q.Invocation = k
			}
		}
	}
	c, ok := g.Calls[q.Invocation]
	if q.Invocation != "" {
		if !ok || q.Current != "" && c.Callee != q.Current {
			return Graph{}, fmt.Errorf("unknown invocation in cached topology")
		}
		q.Current = c.Callee
	}
	if _, ok := g.Sessions[q.Current]; !ok || !strings.HasPrefix(q.Current, node+"/") {
		return Graph{}, fmt.Errorf("unknown current session")
	}
	if c.UpstreamDisabled {
		return Graph{UpstreamStatus: "disabled"}, nil
	}
	out := Graph{Degraded: g.Degraded, MaxSessionUploadBytes: g.MaxSessionUploadBytes, Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Sessions: map[string]Meta{}}
	if q.Invocation == "" {
		return out, nil
	}
	// Visit calls independently, even when they share a native session.
	// Present each session once at its nearest distance, with one witness
	// edge. Re-entry cannot turn the presentation into a session cycle.
	err := g.WalkUpstream([]string{q.Invocation}, load, func(_ string, call Invocation, depth int) {
		add := func(id string, edge [3]string) {
			if _, seen := out.Sessions[id]; seen || id == "" || id == q.Current {
				return
			}
			step := RecallStep{Session: id, Depth: depth + 1}
			if depth > 0 {
				step.Via = call.Callee
			}
			out.Recall = append(out.Recall, step)
			out.Sessions[id] = g.Sessions[id]
			out.Edges = append(out.Edges, edge)
		}
		add(call.Caller, [3]string{call.Caller, "delegates", call.Callee})
		for _, group := range [][]string{call.Prior, call.Sources} {
			for _, id := range group {
				add(id, [3]string{call.Callee, "depends_on", id})
			}
		}
	})
	if err != nil {
		return Graph{}, err
	}
	return out, nil
}

// WithStatus reports readable sources without exposing any session bodies.
func (g Graph) WithStatus() Graph {
	if g.UpstreamStatus != "disabled" {
		g.UpstreamStatus = "no_readable_sessions"
		for _, m := range g.Sessions {
			if m.Readable {
				g.UpstreamStatus = "available"
				break
			}
		}
	}
	return g
}

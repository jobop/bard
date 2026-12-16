package daemon

import (
	"fmt"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Never union the causal histories of independent invocations of one session.
func upstream(g api.Graph, q api.Query, node string) (api.Graph, error) {
	return selectUpstream(g, q, node, nil)
}

func selectUpstream(g api.Graph, q api.Query, node string, load func(string) error) (api.Graph, error) {
	if q.Invocation == "" {
		for k, c := range g.Calls {
			if c.Callee == q.Current {
				if q.Invocation != "" {
					return api.Graph{}, fmt.Errorf("multiple invocations: specify TRACE/SPAN from topology")
				}
				q.Invocation = k
			}
		}
	}
	c, ok := g.Calls[q.Invocation]
	if q.Invocation != "" {
		if !ok || q.Current != "" && c.Callee != q.Current {
			return api.Graph{}, fmt.Errorf("unknown invocation in cached topology")
		}
		q.Current = c.Callee
	}
	if _, ok := g.Sessions[q.Current]; !ok || !strings.HasPrefix(q.Current, node+"/") {
		return api.Graph{}, fmt.Errorf("unknown current session")
	}
	if c.UpstreamDisabled {
		return api.Graph{UpstreamStatus: "disabled"}, nil
	}
	out := api.Graph{Degraded: g.Degraded, MaxSessionUploadBytes: g.MaxSessionUploadBytes, Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Sessions: map[string]api.Meta{}}
	if q.Invocation == "" {
		return out, nil
	}
	// Visit calls independently, even when they share a native session.
	// Present each session once at its nearest distance, with one witness
	// edge. Re-entry cannot turn the presentation into a session cycle.
	err := g.WalkUpstream([]string{q.Invocation}, load, func(_ string, call api.Invocation, depth int) {
		add := func(id string, edge [3]string) {
			if _, seen := out.Sessions[id]; seen || id == "" || id == q.Current {
				return
			}
			step := api.RecallStep{Session: id, Depth: depth + 1}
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
		return api.Graph{}, err
	}
	return out, nil
}

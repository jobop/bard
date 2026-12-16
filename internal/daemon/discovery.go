package daemon

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Never union the causal histories of independent invocations of one session.
func upstream(g api.Graph, q api.Query, node string) (api.Graph, error) {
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
	if c.Caller != "" {
		out.Sessions[c.Caller] = g.Sessions[c.Caller]
		out.Edges = append(out.Edges, [3]string{c.Caller, "delegates", c.Callee})
	}
	for _, prior := range slices.Concat(c.Prior, c.Sources) {
		if _, ok := out.Sessions[prior]; ok || prior == q.Current {
			continue
		}
		out.Sessions[prior] = g.Sessions[prior]
		out.Edges = append(out.Edges, [3]string{c.Callee, "depends_on", prior})
	}
	return out, nil
}

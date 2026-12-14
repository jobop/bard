package daemon

import (
	"fmt"
	"slices"

	"github.com/jobop/bard/internal/api"
)

// Never union the causal histories of independent invocations of one session.
func selectCall(g *api.Graph, q *api.Query) error {
	if q.Invocation == "" {
		for k, c := range g.Calls {
			if c.Callee == q.Current {
				if q.Invocation != "" {
					return fmt.Errorf("multiple invocations: specify TRACE/SPAN from topology")
				}
				q.Invocation = k
			}
		}
	}
	if q.Invocation == "" {
		return nil
	}
	c, ok := g.Calls[q.Invocation]
	if !ok || q.Current != "" && c.Callee != q.Current {
		return fmt.Errorf("unknown invocation in cached topology")
	}
	q.Current = c.Callee
	g.Edges = slices.Clone(g.Edges)
	add := func(e [3]string) {
		if !slices.Contains(g.Edges, e) {
			g.Edges = append(g.Edges, e)
		}
	}
	add([3]string{c.Caller, "delegates", c.Callee})
	for _, prior := range c.Prior {
		add([3]string{c.Callee, "depends_on", prior})
	}
	return nil
}

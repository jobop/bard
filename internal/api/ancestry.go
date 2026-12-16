package api

import (
	"slices"
	"strings"
)

// RecallStep describes the shortest known path to a session. Only the
// metadata is returned. The consumer chooses when to fetch the body.
type RecallStep struct {
	Session string `json:"session"`
	Depth   int    `json:"depth"`
	Via     string `json:"via,omitempty"`
}

// WalkUpstream visits exact invocation keys in breadth-first order. A
// materialized directory can pass nil for load. An indexed reader populates
// g.Calls from one pinned snapshot, one reachable key at a time.
func (g Graph) WalkUpstream(roots []string, load func(string) error, visit func(string, Invocation, int)) error {
	type entry struct {
		key   string
		depth int
	}
	queue := make([]entry, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, key := range roots {
		if !seen[key] {
			seen[key] = true
			queue = append(queue, entry{key, 0})
		}
	}
	for i := 0; i < len(queue); i++ {
		item := queue[i]
		c, ok := g.Calls[item.key]
		if !ok {
			continue
		}
		// A worker may publish its own answer with recall disabled. Retain
		// the dispatch as proof of delivery without expanding its history.
		if item.depth > 0 && c.UpstreamDisabled {
			visit(item.key, Invocation{Caller: c.Caller, Callee: c.Callee, UpstreamDisabled: true, ExpiresAt: c.ExpiresAt}, item.depth)
			continue
		}
		// A standalone handoff can outlive its source in the local cache.
		// Check the exact call before even exposing the delivered session.
		if c.Handoff != "" {
			linked := !c.UpstreamDisabled && slices.Contains(c.ParentCalls, c.Handoff) && slices.Contains(c.Sources, c.HandoffSession)
			if linked && load != nil && !seen[c.Handoff] {
				if err := load(c.Handoff); err != nil {
					return err
				}
			}
			src, found := g.Calls[c.Handoff]
			if !linked || !found || src.Callee != c.HandoffSession || src.Callee == c.Callee || src.Caller != c.Caller {
				c.Sources = slices.DeleteFunc(slices.Clone(c.Sources), func(id string) bool { return id == c.HandoffSession })
				c.Handoff, c.HandoffSession = "", ""
			}
		}
		visit(item.key, c, item.depth)
		if len(c.ParentCalls) == 0 {
			continue
		}
		trace, _, valid := strings.Cut(item.key, "/")
		if !valid || trace == "" {
			continue
		}
		// A filter or expiry may have removed the dependency since join.
		allowed := make(map[string]bool, 1+len(c.Prior)+len(c.Sources))
		allowed[c.Caller] = true
		for _, id := range c.Prior {
			allowed[id] = true
		}
		for _, id := range c.Sources {
			allowed[id] = true
		}
		for _, key := range c.ParentCalls {
			resume := c.Resume != "" && c.Resume == key
			handoff := c.Handoff != "" && c.Handoff == key
			if seen[key] || (!resume && !handoff && !strings.HasPrefix(key, trace+"/")) {
				continue
			}
			if load != nil && !handoff {
				if err := load(key); err != nil {
					return err
				}
			}
			parent, ok := g.Calls[key]
			if !ok || parent.Callee == "" {
				continue
			}
			if resume {
				if parent.Callee != c.Callee || parent.UpstreamDisabled || c.UpstreamDisabled {
					continue
				}
			} else if !allowed[parent.Callee] {
				continue
			}
			seen[key] = true
			queue = append(queue, entry{key, item.depth + 1})
		}
	}
	return nil
}

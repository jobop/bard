package server

import "github.com/jobop/bard/internal/api"

// Edges point from an activation to the activations it depends on. Keys
// identify open spans, so re-entering a session creates a distinct vertex.
type dependencies map[string][]string

// Drop the calls in cyclic strongly connected components, never an arbitrary
// last edge. Replay order must not affect which invocations survive. A caller
// can have unrelated, well-formed branches in the same trace.
func (deps dependencies) discardCycles(g *api.Graph, events map[string]api.Observation) {
	type vertex struct {
		index, low int
		active     bool
	}
	nodes := make(map[string]*vertex, len(deps))
	var stack []string
	var visit func(string)
	visit = func(id string) {
		n := &vertex{index: len(nodes), low: len(nodes), active: true}
		nodes[id] = n
		stack = append(stack, id)
		for _, parent := range deps[id] {
			if m := nodes[parent]; m == nil {
				visit(parent)
				n.low = min(n.low, nodes[parent].low)
			} else if m.active {
				n.low = min(n.low, m.index)
			}
		}
		if n.low != n.index {
			return
		}
		// The join already excludes self-links, so singletons are valid.
		cyclic := stack[len(stack)-1] != id
		for {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			nodes[top].active = false
			if cyclic {
				call := top
				if e := events[top]; e.Parent != "" {
					call = e.Trace + "/" + e.Parent
				}
				delete(g.Calls, call)
			}
			if top == id {
				break
			}
		}
	}
	for id := range deps {
		if nodes[id] == nil {
			visit(id)
		}
	}
}

// Retain only one-hop invocation references, never a flattened ancestor list.
// A root without a call is already represented by its direct session ID.
// Resolve by the matched open span, not by session name or arrival order.
func (deps dependencies) linkCalls(g *api.Graph, events map[string]api.Observation, children map[string]string) {
	keys := make(map[string]string, len(g.Calls))
	for key := range g.Calls {
		if events[key].Kind == "open" {
			keys[key] = key
		} else if open := children[key]; open != "" {
			keys[open] = key
		}
	}
	for open, key := range keys {
		c := g.Calls[key]
		seen := map[string]bool{}
		for _, upstream := range deps[open] {
			if parent, ok := keys[upstream]; ok && !seen[parent] {
				seen[parent] = true
				// A sibling with only the very same caller activation
				// adds no history beyond the receipt already in Prior.
				prev := g.Calls[parent]
				if parent != c.Resume && prev.Resume == "" && prev.Caller != "" && prev.Caller == c.Caller &&
					events[parent].Trace == events[key].Trace &&
					events[parent].Parent == events[key].Parent &&
					len(prev.Prior) == 0 && len(prev.Sources) == 0 {
					continue
				}
				c.ParentCalls = append(c.ParentCalls, parent)
			}
		}
		g.Calls[key] = c
	}
}

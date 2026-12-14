package server

import (
	"slices"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Join by trace and dispatch, ignoring arrival order, clocks and ambiguous IDs.
func discover(g *api.Graph, observations []api.Observation) {
	events := map[string]api.Observation{}
	children := map[string]string{}
	for _, e := range observations {
		if m, ok := g.Sessions[e.Session]; ok && m.Harness != e.Harness {
			continue
		}
		k := e.Trace + "/" + e.Span
		if old, ok := events[k]; ok {
			if slices.Equal(old.Sources, e.Sources) && old.Sequence == e.Sequence && old.Session == e.Session && old.Kind == e.Kind && old.Parent == e.Parent && old.Harness == e.Harness && slices.Equal(old.Links, e.Links) {
				continue
			}
			events[k] = api.Observation{}
		} else {
			events[k] = e
		}
	}
	// Deduplicate live and archived spans before matching children. Distinct
	// activations under a single dispatch are ambiguous even for the same ID.
	for _, e := range events {
		if e.Kind != "open" {
			continue
		}
		if _, ok := g.Sessions[e.Session]; !ok {
			g.Sessions[e.Session] = api.Meta{Harness: e.Harness, Provider: e.Harness, Retrieval: "observed"}
		}
		if e.Parent != "" {
			k := e.Trace + "/" + e.Parent
			if _, ok := children[k]; ok {
				children[k] = ""
			} else {
				children[k] = e.Session
			}
		}
	}
	for k, child := range children {
		d := events[k]
		root := events[d.Trace+"/"+d.Parent]
		if child == "" || d.Kind != "dispatch" || root.Kind != "open" || root.Session != d.Session || d.Session == child {
			continue
		}
		if g.Calls == nil {
			g.Calls = map[string]api.Invocation{}
		}
		g.Calls[k] = api.Invocation{Caller: d.Session, Callee: child}
	}
	index := receipts(observations)
	for k, c := range g.Calls {
		d := events[k]
		for _, link := range index.before(d) {
			r := events[d.Trace+"/"+link]
			previous := d.Trace + "/" + r.Parent
			p, ok := g.Calls[previous]
			if !ok || previous == k || r.Kind != "receive" || r.Session != c.Caller || p.Caller != c.Caller || events[previous].Parent != d.Parent || p.Callee == c.Callee {
				continue
			}
			if !slices.Contains(c.Prior, p.Callee) {
				c.Prior = append(c.Prior, p.Callee)
			}
		}
		g.Calls[k] = c
	}
	joinSources(g, events)
}

// Return only orphan parent IDs on traces with a local caller. The node must
// still match the full trace/span pair to its own pending shell invocation.
func unmatchedParents(rows []api.Observation, node string) []string {
	roots, known := map[string]bool{}, map[string]bool{}
	for _, e := range rows {
		if e.Kind == "open" && strings.HasPrefix(e.Session, node+"/") {
			roots[e.Trace] = true
		}
		if e.Kind == "dispatch" {
			known[e.Trace+"/"+e.Span] = true
		}
	}
	var out []string
	for _, e := range rows {
		if e.Kind != "open" || e.Parent == "" || !roots[e.Trace] || strings.HasPrefix(e.Session, node+"/") {
			continue
		}
		key := e.Trace + "/" + e.Parent
		if !known[key] {
			out = append(out, key)
			known[key] = true
		}
	}
	return out
}

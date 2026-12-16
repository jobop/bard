package server

import (
	"slices"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Join by trace and dispatch, ignoring arrival order, clocks and ambiguous IDs.
func discover(g *api.Graph, observations []api.Observation) {
	joinCalls(g, observations, 0)
}

// Both values already have the same trace/span key. Ignore reception
// timestamps when identifying a replay.
func sameObservation(old, e api.Observation) bool {
	return old.Resume == e.Resume && old.After == e.After && old.UpstreamDisabled == e.UpstreamDisabled && slices.Equal(old.Sources, e.Sources) && old.Sequence == e.Sequence && old.Session == e.Session && old.Kind == e.Kind && old.Parent == e.Parent && old.Harness == e.Harness && slices.Equal(old.Links, e.Links)
}

// Archive confirmation uses a zero retention window to check all historical evidence.
func joinCalls(g *api.Graph, observations []api.Observation, ttl int64) {
	events := map[string]api.Observation{}
	children := map[string]string{}
	for _, e := range observations {
		if m, ok := g.Sessions[e.Session]; ok && m.Harness != e.Harness {
			continue
		}
		k := e.Trace + "/" + e.Span
		if old, ok := events[k]; ok {
			if sameObservation(old, e) {
				// A replay never extends the lifetime of the original event.
				if old.RecordedAt == 0 || e.RecordedAt > 0 && e.RecordedAt < old.RecordedAt {
					events[k] = e
				}
				continue
			}
			events[k] = api.Observation{}
		} else {
			events[k] = e
		}
	}
	// Deduplicate live and archived spans before matching children. Distinct
	// activations under a single dispatch are ambiguous even for the same ID.
	for openKey, e := range events {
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
				children[k] = openKey
			}
		}
	}
	deps := dependencies{}
	for k, openKey := range children {
		child := events[openKey]
		d := events[k]
		root := events[d.Trace+"/"+d.Parent]
		if child.Session == "" || d.Kind != "dispatch" || root.Kind != "open" || root.Session != d.Session || root.Harness != d.Harness || d.Session == child.Session {
			continue
		}
		if g.Calls == nil {
			g.Calls = map[string]api.Invocation{}
		}
		deps[openKey] = append(deps[openKey], d.Trace+"/"+d.Parent)
		g.Calls[k] = api.Invocation{Caller: d.Session, Callee: child.Session, UpstreamDisabled: child.UpstreamDisabled}
	}
	// Live leases and archives can replay the same receipt many times.
	// Build the index only from unambiguous, already joined events.
	index := receiptIndex{}
	for _, r := range events {
		if r.Kind != "receive" {
			continue
		}
		key := r.Trace + "/" + r.Parent
		if _, ok := g.Calls[key]; ok {
			index.add(events[key], r)
		}
	}
	index.sort()
	for k, c := range g.Calls {
		d := events[k]
		for _, link := range index.before(d) {
			r := events[d.Trace+"/"+link]
			previous := d.Trace + "/" + r.Parent
			p, ok := g.Calls[previous]
			if !ok || previous == k || !validReceipt(events[previous], r) || r.Session != c.Caller || p.Caller != c.Caller || events[previous].Parent != d.Parent || p.Callee == c.Callee {
				continue
			}
			// Both records belong to the same caller. Keep the original
			// upstream set of live calls, without adding stale results to new ones.
			if ttl > 0 && (events[previous].RecordedAt == 0 || d.RecordedAt >= events[previous].RecordedAt+ttl) {
				continue
			}
			deps[children[k]] = append(deps[children[k]], children[previous])
			if !slices.Contains(c.Prior, p.Callee) {
				c.Prior = append(c.Prior, p.Callee)
			}
		}
		g.Calls[k] = c
	}
	joinContinuations(g, events, children, deps, ttl)
	joinSources(g, events, deps)
	deps.discardCycles(g, events)
	deps.linkCalls(g, events, children)
	if ttl > 0 {
		// The key names the original dispatch, or the open of a linked root.
		// Neither a late result nor another activation can extend this lease.
		for key, c := range g.Calls {
			at := events[key].RecordedAt
			if at <= 0 {
				delete(g.Calls, key)
				continue
			}
			c.ExpiresAt = at + ttl
			g.Calls[key] = c
		}
		for _, e := range events {
			if e.Kind != "open" && e.Kind != "dispatch" && e.Kind != "publish" {
				continue
			}
			if m, ok := g.Sessions[e.Session]; ok && m.Retrieval == "observed" {
				m.StartedAt = max(m.StartedAt, e.RecordedAt)
				m.ExpiresAt = m.StartedAt + ttl
				g.Sessions[e.Session] = m
			}
		}
	}
}

// Return only orphan parent IDs on traces with a local caller. The node must
// still match the full trace/span pair to its own pending shell invocation.
// The second result flags potential hints for *any* node, even if this
// particular viewer receives none. Such responses cannot be shared.
func unmatchedParents(rows []api.Observation, node string) ([]string, bool) {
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
	private := false
	for _, e := range rows {
		if e.Kind != "open" || e.Parent == "" {
			continue
		}
		key := e.Trace + "/" + e.Parent
		if !known[key] {
			private = true
			if roots[e.Trace] && !strings.HasPrefix(e.Session, node+"/") {
				out = append(out, key)
				known[key] = true
			}
		}
	}
	return out, private
}

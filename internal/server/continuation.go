package server

import "github.com/jobop/bard/internal/api"

// A different trace can resume exactly one completed invocation. Both ends
// must agree on the dispatcher and the native session. The later result is
// a separate delivery, not a claim that the old turn had already seen it.
func joinContinuations(g *api.Graph, events map[string]api.Observation, children map[string]string, deps dependencies, ttl int64) {
	for key, c := range g.Calls {
		d := events[key]
		if d.Resume == "" || d.Kind != "dispatch" || c.UpstreamDisabled {
			continue
		}
		receipt := func(ref string) (string, bool) {
			r, ok := events[ref]
			if !ok || r.Session != d.Session || r.Harness != d.Harness || r.Sequence <= 0 {
				return "", false
			}
			prior := r.Trace + "/" + r.Parent
			old := events[prior]
			if prior == key || !validReceipt(old, r) || (ttl > 0 && (old.RecordedAt <= 0 || d.RecordedAt >= old.RecordedAt+ttl)) {
				return "", false
			}
			if d.Trace == old.Trace && d.Parent == old.Parent && r.Sequence >= d.Sequence {
				return "", false
			}
			_, ok = g.Calls[prior]
			return prior, ok
		}
		prev, ok := receipt(d.Resume)
		if !ok || g.Calls[prev].Callee != c.Callee || g.Calls[prev].UpstreamDisabled || events[children[prev]].Harness != events[children[key]].Harness {
			continue
		}
		if d.After != "" {
			last, valid := receipt(d.After)
			if !valid || events[last].Trace != events[prev].Trace || events[last].Parent != events[prev].Parent || events[d.After].Sequence <= events[d.Resume].Sequence || g.Calls[last].Callee == c.Callee {
				continue
			}
			c.Sources = append(c.Sources, g.Calls[last].Callee)
			deps[children[key]] = append(deps[children[key]], children[last])
		}
		c.Resume = prev
		deps[children[key]] = append(deps[children[key]], children[prev])
		g.Calls[key] = c
	}
}

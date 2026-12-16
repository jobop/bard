package server

import "github.com/jobop/bard/internal/api"

// A dispatcher can resume a native session or hand a specific result to a
// different session. Only the latter follows the source's own ancestry.
// A paired after link still delivers just the later result to a resumed turn.
func joinContinuations(g *api.Graph, events map[string]api.Observation, children map[string]string, deps dependencies, ttl int64) {
	for key, c := range g.Calls {
		d := events[key]
		if (d.Resume == "" && d.After == "") || d.Kind != "dispatch" || d.Sequence <= 0 || c.UpstreamDisabled {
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
		if d.Resume != "" {
			prev, ok := receipt(d.Resume)
			if !ok || g.Calls[prev].Callee != c.Callee || g.Calls[prev].UpstreamDisabled || events[children[prev]].Harness != events[children[key]].Harness {
				continue
			}
			c.Resume = prev
		}
		if d.After != "" {
			last, valid := receipt(d.After)
			if !valid || g.Calls[last].Callee == c.Callee {
				continue
			}
			if c.Resume == "" {
				if d.Trace == events[last].Trace {
					continue
				}
				c.Handoff = last
				c.HandoffSession = g.Calls[last].Callee
			} else if prev := events[c.Resume]; events[last].Trace != prev.Trace || events[last].Parent != prev.Parent || events[d.After].Sequence <= events[d.Resume].Sequence {
				continue
			}
			c.Sources = append(c.Sources, g.Calls[last].Callee)
			deps[children[key]] = append(deps[children[key]], children[last])
		}
		if c.Resume != "" {
			deps[children[key]] = append(deps[children[key]], children[c.Resume])
		}
		g.Calls[key] = c
	}
}

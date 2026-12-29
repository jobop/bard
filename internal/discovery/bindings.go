package discovery

import (
	"slices"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Binding stays local. The registry only receives the opaque session alias.
type Binding struct{ Session, Harness, NativeID string }

func (b *Buffer) remember(e api.Observation, native string) {
	if native == "" || !b.cfg.Publishes() || e.Kind != "open" {
		return
	}
	if _, ok := b.cfg.AutoPublish[e.Harness]; !ok {
		return
	}
	_, alias, _ := strings.Cut(e.Session, "/")
	if _, configured := b.cfg.Sessions[alias]; configured {
		return
	}
	b.bindings = slices.DeleteFunc(b.bindings, func(x Binding) bool { return x.Session == e.Session })
	b.bindings = append(b.bindings, Binding{e.Session, e.Harness, native})
	if len(b.bindings) > api.MaxNodeSessions-len(b.cfg.Sessions) {
		b.bindings = b.bindings[1:]
	}
}
func (b *Buffer) Bindings() []Binding {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.bindings)
}

// Include local dispatches needed to join the archived session to later calls.
func (b *Buffer) Evidence(id string) []api.Observation {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.promote()
	traces := map[string]bool{}
	for _, e := range b.events {
		if e.Session == id && e.Kind == "open" {
			traces[e.Trace] = true
		}
	}
	var out []api.Observation
	for _, e := range b.events {
		if traces[e.Trace] {
			out = append(out, e)
		}
	}
	return out
}

// EvidenceLookup takes one consistent snapshot for a whole archive pass.
// Keep positions per trace so interleaved traces retain observation order
// without making one copy per participant in a large shared trace.
func (b *Buffer) EvidenceLookup() func(string) []api.Observation {
	b.mu.Lock()
	b.promote()
	rows := slices.Clone(b.events)
	b.mu.Unlock()

	sessions := make(map[string][]string, len(rows))
	traces := make(map[string][]int, len(rows))
	for i, e := range rows {
		traces[e.Trace] = append(traces[e.Trace], i)
		if e.Kind == "open" {
			sessions[e.Session] = append(sessions[e.Session], e.Trace)
		}
	}
	return func(id string) []api.Observation {
		var positions []int
		switch opened := sessions[id]; len(opened) {
		case 0:
			return []api.Observation{}
		case 1:
			positions = traces[opened[0]]
			if len(positions) == 1 {
				i := positions[0]
				return rows[i : i+1 : i+1]
			}
		default:
			seen := map[string]bool{}
			for _, trace := range opened {
				if !seen[trace] {
					positions = append(positions, traces[trace]...)
					seen[trace] = true
				}
			}
			slices.Sort(positions)
		}
		out := make([]api.Observation, len(positions))
		for i, pos := range positions {
			out[i] = rows[pos]
		}
		return out
	}
}

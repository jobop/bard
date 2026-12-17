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

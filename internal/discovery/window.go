package discovery

import "github.com/jobop/bard/internal/api"

// Calls observed by other nodes can identify a local shell as a delegation.
// The graph is immutable after publication. A missing match is inconclusive.
func (b *Buffer) Confirm(calls map[string]api.Invocation, parents ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.shell.changed = true
	b.calls = calls
	b.remote = make(map[string]bool, len(parents))
	for _, key := range parents {
		b.remote[key] = true
		if _, staged := b.shell.items[key]; staged && !b.eventKeys[key] {
			b.notify()
		}
	}
}

// Reserve the newest quarter for events that may still arrive out of order.
// Evict unconfirmed tool traffic before known agent calls and their receipts.
func (b *Buffer) evict(in api.Observation) {
	type key struct{ trace, span string }
	known := map[key]bool{}
	note := func(e api.Observation) {
		if e.Kind == "open" && e.Parent != "" {
			known[key{e.Trace, e.Parent}] = true
		}
	}
	note(in)
	for _, e := range b.events {
		note(e)
	}
	victim := 0
	for i, e := range b.events[:api.MaxObservations*3/4] {
		if e.Kind == "open" {
			continue
		}
		span := e.Span
		if e.Kind == "receive" {
			span = e.Parent
		}
		if _, ok := b.calls[e.Trace+"/"+span]; !ok && !known[key{e.Trace, span}] {
			victim = i
			break
		}
	}
	gone := b.events[victim]
	delete(b.eventKeys, gone.Trace+"/"+gone.Span)
	b.events = append(b.events[:victim], b.events[victim+1:]...)
}

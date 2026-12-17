package discovery

import (
	"maps"
	"slices"

	"github.com/jobop/bard/internal/api"
)

// Starts are checkpointed separately from the bounded observation ring.
// A receipt, a read and a registration retry never renew a session.
func (b *Buffer) Starts(now, ttl int64, callLimit ...int64) map[string]int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ttl > 0 && b.policy != ttl {
		b.policy = ttl
		b.unsaved = true
	}
	next := map[string]int64{}
	for alias := range b.cfg.Sessions {
		id := b.cfg.Node + "/" + alias
		next[id] = b.starts[id]
	}
	for _, v := range b.bindings {
		next[v.Session] = b.starts[v.Session]
	}
	for _, e := range b.events {
		if _, ok := next[e.Session]; ok && (e.Kind == "open" || e.Kind == "dispatch" || e.Kind == "publish") {
			next[e.Session] = max(next[e.Session], e.RecordedAt)
		}
	}
	// Static bindings stay as bounded markers across restarts. A new open can
	// reactivate an expired alias even if the file digest has not changed.
	for id, at := range next {
		if at == 0 {
			next[id] = now
		}
	}
	if ttl > 0 {
		callTTL := ttl
		if len(callLimit) > 0 && callLimit[0] > 0 {
			callTTL = min(ttl, callLimit[0])
		}
		if rows := api.TrimObservations(b.events, now-callTTL); len(rows) != len(b.events) {
			b.events = rows
			b.eventKeys = nil
			b.dirty, b.unsaved = true, true
		}
		b.bindings = slices.DeleteFunc(b.bindings, func(v Binding) bool {
			if next[v.Session]+ttl > now {
				return false
			}
			delete(next, v.Session)
			b.dirty, b.unsaved = true, true
			return true
		})
	}
	if !maps.Equal(b.starts, next) {
		b.starts = next
		b.unsaved = true
	}
	return next
}

func (b *Buffer) Policy() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.policy
}

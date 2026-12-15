package discovery

import (
	"context"
	"time"

	"github.com/jobop/bard/internal/api"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/otel/trace"
)

const maxShell = 4096

type candidate struct {
	trace, span, root string
	start, end        int64
	expires           time.Time
	dispatched        int64
}
type shellWindow struct {
	changed bool
	expiry  time.Time
	items   map[string]candidate
	order   []string
}

func (b *Buffer) consumeLogs(_ context.Context, data plog.Logs) error {
	rs := data.ResourceLogs()
	for i := 0; i < rs.Len(); i++ {
		scopes := rs.At(i).ScopeLogs()
		for j := 0; j < scopes.Len(); j++ {
			scope := scopes.At(j)
			if scope.Scope().Name() != "bard.shell" {
				continue
			}
			records := scope.LogRecords()
			for k := 0; k < records.Len(); k++ {
				r := records.At(k)
				if r.TraceID().IsEmpty() || r.SpanID().IsEmpty() {
					continue
				}
				root, ok := r.Attributes().Get("bard.root")
				start, ok1 := r.Attributes().Get("bard.dispatch")
				end, ok2 := r.Attributes().Get("bard.receive")
				if !ok || !ok1 || !ok2 {
					continue
				}
				c := candidate{trace: r.TraceID().String(), span: r.SpanID().String(), root: root.Str(), start: start.Int(), end: end.Int()}
				if _, err := trace.SpanIDFromHex(c.root); err != nil || c.root == c.span || c.start < 1 || c.start > 1<<53-1 || c.end > 1<<53-1 || c.end != 0 && c.end <= c.start {
					continue
				}
				b.stage(c)
			}
		}
	}
	return b.Flush()
}

// Staging does not dirty the registry, occupy the observation window or
// contribute to the evidence digest. A completion can arrive before its start.
func (b *Buffer) stage(c candidate) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := &b.shell
	if w.items == nil {
		w.items = map[string]candidate{}
	}
	key := c.trace + "/" + c.span
	now := time.Now()
	c.dispatched = now.Unix()
	if prev, ok := w.items[key]; ok {
		c.dispatched = prev.dispatched
		if prev.start != c.start || prev.root != c.root || prev.end != 0 || c.end == 0 {
			return
		}
	} else {
		if len(w.order) >= maxShell {
			delete(w.items, w.order[0])
			w.order = w.order[1:]
		}
		w.order = append(w.order, key)
	}
	c.expires = now.Add(10 * time.Minute)
	b.unsaved = true
	w.items[key] = c
	w.changed = true
}

// Called under b.mu before either registry snapshot or archive publication.
func (b *Buffer) promote() {
	w := &b.shell
	now := time.Now()
	// Archive scans may ask for every session in the same tick.
	if len(w.order) == 0 || !w.changed && now.Before(w.expiry) {
		return
	}
	roots := map[string]api.Observation{}
	children := map[string]bool{}
	for _, e := range b.events {
		if e.Kind == "open" {
			roots[e.Trace+"/"+e.Span] = e
			if e.Parent != "" {
				children[e.Trace+"/"+e.Parent] = true
			}
		}
	}
	w.changed = false
	w.expiry = now.Add(10 * time.Minute)
	keep := w.order[:0]
	for _, key := range w.order {
		c := w.items[key]
		if now.After(c.expires) {
			delete(w.items, key)
			continue
		}
		if c.expires.Before(w.expiry) {
			w.expiry = c.expires
		}
		root, ok := roots[c.trace+"/"+c.root]
		_, confirmed := b.calls[key]
		if !ok || (!children[key] && !b.remote[key] && !confirmed) {
			keep = append(keep, key)
			continue
		}
		d := api.Observation{RecordedAt: c.dispatched, Session: root.Session, Harness: root.Harness, Kind: "dispatch", Trace: c.trace, Span: c.span, Parent: c.root, Sequence: c.start}
		b.record(d, "")
		if c.end == 0 {
			keep = append(keep, key)
			continue
		}
		// Derive a stable receipt ID so retries cannot create a second receipt.
		d.RecordedAt = c.expires.Add(-10 * time.Minute).Unix()
		d.Kind, d.Parent, d.Span, d.Sequence = "receive", c.span, api.Digest([]byte("receive/" + key))[:16], c.end
		b.record(d, "")
		delete(w.items, key)
	}
	w.order = keep
}

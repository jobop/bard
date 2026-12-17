package server

import (
	"slices"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Store discovery evidence in the same atomic record as its archive pointer.
type archived struct {
	Stamp    int64             `json:"stamp,omitempty"`
	Open     bool              `json:"unauthenticated,omitempty"`
	Meta     api.Meta          `json:"meta"`
	Evidence []api.Observation `json:"evidence,omitempty"`
}

func (s *Registry) retain(p api.Publication, node, namespace string) (archived, bool) {
	if len(p.Evidence) > api.MaxObservations {
		return archived{}, false
	}
	traces := map[string]bool{}
	for _, e := range p.Evidence {
		if !e.Valid(node) {
			return archived{}, false
		}
		if e.Session == p.Session && e.Kind == "open" && e.Harness == p.Meta.Harness {
			traces[e.Trace] = true
		}
	}
	for _, e := range p.Evidence {
		if !traces[e.Trace] {
			return archived{}, false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record := archived{Meta: p.Meta, Open: s.cfg.Auth.None()}
	// Cover an explicit upload racing the publisher's first registration.
	for k, l := range s.nodes {
		if k != namespace+"/"+node && !strings.HasPrefix(k, namespace+"/"+node+"/") {
			continue
		}
		for _, e := range l.Observations {
			if e.Session == p.Session && e.Kind == "open" && e.Harness == p.Meta.Harness {
				traces[e.Trace] = true
			}
		}
	}
	seen := map[string]int{}
	add := func(events []api.Observation) {
		for _, e := range events {
			key := e.Trace + "/" + e.Span
			if traces[e.Trace] {
				if i, exists := seen[key]; exists {
					prev := &record.Evidence[i]
					if sameObservation(*prev, e) && (prev.RecordedAt == 0 || e.RecordedAt > 0 && e.RecordedAt < prev.RecordedAt) {
						prev.RecordedAt = e.RecordedAt
					}
					continue
				}
				seen[key] = len(record.Evidence)
				record.Evidence = append(record.Evidence, e)
			}
		}
	}
	add(p.Evidence)
	for n, l := range s.nodes {
		if strings.HasPrefix(n, namespace+"/") {
			add(l.Observations)
		}
	}
	if old, ok := s.saved[namespace+"/"+p.Session]; ok && !old.Meta.Expired(time.Now().Unix()) && old.Meta.Harness == p.Meta.Harness && old.Meta.Address == p.Meta.Address {
		// A replacement SDK process can advance the same Session before the
		// previous worker's event batch arrives. Preserve the original timestamps
		// only when no new trace was supplied. Explicit traces stay scoped below.
		takeover := old.Meta.Format == "session-json" && p.Meta.Format == "session-json" &&
			old.Meta.Revision > 0 && p.Meta.Revision > old.Meta.Revision
		if len(traces) == 0 && (old.Meta.Version == p.Meta.Version || takeover) {
			record.Evidence = slices.Clone(old.Evidence)
		} else {
			add(old.Evidence)
		}
	}
	if s.cfg.CallTTLSeconds > 0 {
		record.Evidence = api.TrimObservations(record.Evidence, time.Now().Unix()-s.cfg.CallTTLSeconds)
	}
	record.Evidence = related(p.Session, record.Evidence)
	return record, true
}

func (s *Registry) restore(namespace string, record archived, events *[]api.Observation) {
	for _, e := range record.Evidence {
		owner, _, _ := strings.Cut(e.Session, "/")
		if s.accepts(owner, namespace) && e.Valid(owner) {
			*events = append(*events, e)
		}
	}
}

// Keep only the calls involving this session and the receipts needed to
// interpret their prior results. Ordinary shell commands have no child open.
func related(id string, rows []api.Observation) []api.Observation {
	type key struct{ trace, span string }
	byID := map[key]api.Observation{}
	children := map[key][]key{}
	keep := map[key]bool{}
	for _, e := range rows {
		k := key{e.Trace, e.Span}
		byID[k] = e
		if e.Kind == "publish" && e.Session == id {
			keep[k] = true
			keep[key{e.Trace, e.Parent}] = true
		}
		if e.Kind == "open" {
			if e.Session == id {
				keep[k] = true
			}
			if e.Parent != "" {
				p := key{e.Trace, e.Parent}
				children[p] = append(children[p], k)
			}
		}
	}
	involves := func(k key) bool {
		if byID[k].Session == id {
			return true
		}
		for _, c := range children[k] {
			if byID[c].Session == id {
				return true
			}
		}
		return false
	}
	mark := func(k key) {
		if d := byID[k]; d.Kind == "dispatch" {
			keep[k] = true
			keep[key{k.trace, d.Parent}] = true
			for _, c := range children[k] {
				keep[c] = true
			}
		}
	}
	// A caller may publish before a worker opens, or before registration
	// reaches the server. Keep its own ordered dispatches for late receipts.
	for k, e := range byID {
		if e.Session != id {
			continue
		}
		if e.Kind == "dispatch" && e.Sequence > 0 {
			mark(k)
		}
		if e.Kind == "finish" && byID[key{e.Trace, e.Parent}].Session == id {
			keep[k] = true
		}
	}
	index := receiptIndex{}
	for _, r := range rows {
		if r.Kind == "receive" {
			parent := key{r.Trace, r.Parent}
			if len(children[parent]) == 1 {
				index.add(byID[parent], r)
			}
		}
	}
	index.sort()
	for k := range children {
		d := byID[k]
		if d.Kind != "dispatch" {
			continue
		}
		links := index.before(d)
		matched := involves(k)
		for _, link := range links {
			r := byID[key{k.trace, link}]
			if r.Kind == "receive" && involves(key{k.trace, r.Parent}) {
				matched = true
			}
		}
		if !matched {
			continue
		}
		mark(k)
		for _, link := range links {
			rk := key{k.trace, link}
			r := byID[rk]
			previous := key{k.trace, r.Parent}
			if r.Kind == "receive" && len(children[previous]) > 0 {
				keep[rk] = true
				mark(previous)
			}
		}
	}
	out := make([]api.Observation, 0, len(keep))
	for _, e := range rows {
		// Retain the final receipt even when no subsequent dispatch refers to it.
		// Otherwise a cold restore assigns the longer idle timeout to a finished call.
		parent := key{e.Trace, e.Parent}
		if keep[key{e.Trace, e.Span}] || (e.Kind == "receive" && keep[parent] && validReceipt(byID[parent], e)) {
			out = append(out, e)
		}
	}
	return out
}

package server

import (
	"cmp"
	"slices"

	"github.com/jobop/bard/internal/api"
)

// Each open has its own logical counter. Never compare different callers,
// process lifetimes, wall clocks or collector arrival times.
type scope struct{ trace, session, root string }
type receiptIndex map[scope][]api.Observation

func receipts(rows []api.Observation) receiptIndex {
	idx := receiptIndex{}
	dispatch := map[string]api.Observation{}
	children := map[string]bool{}
	for _, e := range rows {
		switch e.Kind {
		case "dispatch":
			dispatch[e.Trace+"/"+e.Span] = e
		case "open":
			children[e.Trace+"/"+e.Parent] = true
		}
	}
	for _, r := range rows {
		if r.Kind != "receive" || r.Sequence == 0 {
			continue
		}
		key := r.Trace + "/" + r.Parent
		d := dispatch[key]
		if !children[key] || d.Session != r.Session || d.Sequence <= 0 || r.Sequence <= d.Sequence {
			continue
		}
		k := scope{d.Trace, d.Session, d.Parent}
		idx[k] = append(idx[k], r)
	}
	for _, list := range idx {
		slices.SortFunc(list, func(a, b api.Observation) int { return cmp.Compare(b.Sequence, a.Sequence) })
	}
	return idx
}
func (idx receiptIndex) before(d api.Observation) []string {
	if d.Sequence == 0 {
		return d.Links
	}
	var links []string
	for _, r := range idx[scope{d.Trace, d.Session, d.Parent}] {
		if r.Sequence < d.Sequence {
			links = append(links, r.Span)
		}
	}
	return links
}

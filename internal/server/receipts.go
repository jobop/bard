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

// A receipt must use the same caller and ordering scheme as its dispatch.
// Older clients use explicit links with both counters set to zero.
func validReceipt(d, r api.Observation) bool {
	return d.Kind == "dispatch" && r.Kind == "receive" && d.Trace == r.Trace &&
		d.Span == r.Parent && d.Session == r.Session && d.Harness == r.Harness &&
		((d.Sequence == 0 && r.Sequence == 0) || (d.Sequence > 0 && r.Sequence > d.Sequence))
}

func (idx receiptIndex) add(d, r api.Observation) {
	if r.Sequence == 0 || !validReceipt(d, r) {
		return
	}
	k := scope{d.Trace, d.Session, d.Parent}
	idx[k] = append(idx[k], r)
}

func (idx receiptIndex) sort() {
	for _, list := range idx {
		slices.SortFunc(list, func(a, b api.Observation) int {
			if a.Sequence != b.Sequence {
				return cmp.Compare(b.Sequence, a.Sequence)
			}
			return cmp.Compare(a.Span, b.Span)
		})
	}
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

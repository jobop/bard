package api

import (
	"fmt"
	"slices"
	"strings"
)

// Recovery selects one caller activation by an exact, previously saved SDK
// delivery. Neither a trace alone nor a reused alias identifies an activation.
type Recovery struct {
	Session string
	Harness string
	Anchor  string
}

func (q Recovery) Valid(node string) bool {
	return ValidID(q.Session) && strings.HasPrefix(q.Session, node+"/") && ValidCall(q.Anchor) && q.Harness != ""
}

// Select ignores other activations, and refuses conflicting copies. Keep the
// earliest observation time so replay never restarts the retention clock.
func (q Recovery) Select(rows []Observation, cutoff int64) ([]Observation, error) {
	trace, span, _ := strings.Cut(q.Anchor, "/")
	events := map[string]Observation{}
	conflicts := map[string]bool{}
	for _, e := range rows {
		if e.Session != q.Session || e.Harness != q.Harness || e.Trace != trace {
			continue
		}
		if len(events) >= MaxObservations {
			if _, ok := events[e.Span]; !ok {
				return nil, fmt.Errorf("activation history exceeds recovery limit")
			}
		}
		if old, ok := events[e.Span]; ok {
			if !old.SameEvent(e) {
				conflicts[e.Span] = true
			}
			e.RecordedAt = min(e.RecordedAt, old.RecordedAt)
		}
		events[e.Span] = e
	}
	anchor := events[span]
	root := anchor
	if root.Kind == "receive" {
		root = events[root.Parent]
	}
	if root.Kind == "dispatch" || root.Kind == "finish" {
		root = events[root.Parent]
	}
	if root.Kind != "open" || root.RecordedAt <= cutoff || anchor.RecordedAt <= cutoff {
		return nil, fmt.Errorf("activation not available")
	}
	selected := []Observation{root}
	seq := map[int64]bool{}
	receipts := map[string]bool{}
	found := false
	for _, e := range events {
		if e.RecordedAt <= cutoff {
			continue
		}
		switch e.Kind {
		case "open":
			if e.Span != root.Span {
				continue
			}
		case "dispatch", "finish":
			if e.Parent != root.Span {
				continue
			}
		case "receive":
			parent := events[e.Parent]
			if parent.Kind != "dispatch" || parent.Parent != root.Span || parent.RecordedAt <= cutoff {
				continue
			}
			if receipts[e.Parent] || e.Sequence <= parent.Sequence {
				return nil, fmt.Errorf("ambiguous receipt")
			}
			receipts[e.Parent] = true
		default:
			continue
		}
		if conflicts[e.Span] {
			return nil, fmt.Errorf("conflicting activation records")
		}
		if e.Kind == "dispatch" || e.Kind == "receive" {
			if e.Sequence <= 0 || seq[e.Sequence] {
				return nil, fmt.Errorf("ambiguous activation order")
			}
			seq[e.Sequence] = true
		}
		if e.Span == span {
			found = true
		}
		if e.Span != root.Span {
			selected = append(selected, e)
		}
	}
	if !found || len(selected) > MaxObservations {
		return nil, fmt.Errorf("invalid recovery anchor or size")
	}
	slices.SortFunc(selected[1:], func(a, b Observation) int {
		if a.Sequence < b.Sequence {
			return -1
		}
		if a.Sequence > b.Sequence {
			return 1
		}
		return strings.Compare(a.Span, b.Span)
	})
	return selected, nil
}

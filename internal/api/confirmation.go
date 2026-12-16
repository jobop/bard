package api

import (
	"slices"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

type ArchiveCheck struct {
	Session      string                `json:"session"`
	Version      string                `json:"version"`
	Calls        map[string]Invocation `json:"calls,omitempty"`
	SnapshotOnly bool                  `json:"snapshot_only,omitempty"`
}

func ValidCall(key string) bool {
	t, s, ok := strings.Cut(key, "/")
	if !ok {
		return false
	}
	_, a := trace.TraceIDFromHex(t)
	_, b := trace.SpanIDFromHex(s)
	return a == nil && b == nil
}

func (c Invocation) Involves(id string) bool {
	return c.Callee == id || c.Caller == id || slices.Contains(c.Prior, id) || slices.Contains(c.Sources, id)
}

// A processor may hide some upstreams, but every requested edge must survive.
func (c Invocation) Covers(want Invocation) bool {
	if want.Handoff != "" && (want.Handoff != c.Handoff || want.HandoffSession != c.HandoffSession || !slices.Contains(c.ParentCalls, want.Handoff)) {
		return false
	}
	if want.Resume != "" && (want.Resume != c.Resume || !slices.Contains(c.ParentCalls, want.Resume)) {
		return false
	}
	if want.UpstreamDisabled && !c.UpstreamDisabled || c.Callee != want.Callee || want.Caller != "" && c.Caller != want.Caller {
		return false
	}
	for _, id := range want.Prior {
		if !slices.Contains(c.Prior, id) {
			return false
		}
	}
	for _, id := range want.Sources {
		if !slices.Contains(c.Sources, id) {
			return false
		}
	}
	return true
}

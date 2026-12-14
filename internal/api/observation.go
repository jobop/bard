package api

import (
	"strings"

	"go.opentelemetry.io/otel/trace"
)

// Observation is the complete allowlist for live trace metadata.
type Observation struct {
	Sequence int64    `json:"sequence,omitempty"`
	Session  string   `json:"session"`
	Harness  string   `json:"harness"`
	Kind     string   `json:"kind"`
	Trace    string   `json:"trace"`
	Span     string   `json:"span"`
	Parent   string   `json:"parent,omitempty"`
	Links    []string `json:"links,omitempty"`
}

const MaxObservations = 256
const MaxLinks = 16

func (e Observation) Valid(node string) bool {
	if e.Sequence < 0 || e.Sequence > 1<<53-1 || e.Sequence != 0 && (e.Kind == "open" || len(e.Links) > 0) {
		return false
	}
	if !ValidID(e.Session) || !strings.HasPrefix(e.Session, node+"/") || len(e.Links) > MaxLinks {
		return false
	}
	switch e.Harness {
	case "dsh", "opencode", "pi":
	default:
		return false
	}
	if _, err := trace.TraceIDFromHex(e.Trace); err != nil {
		return false
	}
	if _, err := trace.SpanIDFromHex(e.Span); err != nil {
		return false
	}
	switch e.Kind {
	case "open":
		if e.Parent == "" {
			return len(e.Links) == 0
		}
	case "dispatch", "receive":
	default:
		return false
	}
	if _, err := trace.SpanIDFromHex(e.Parent); err != nil || e.Parent == e.Span {
		return false
	}
	if e.Kind != "dispatch" && len(e.Links) > 0 {
		return false
	}
	for _, id := range e.Links {
		if _, err := trace.SpanIDFromHex(id); err != nil {
			return false
		}
	}
	return true
}

// Calls are keyed by trace ID and dispatch span ID, never by wall time.
type Invocation struct {
	Caller string   `json:"caller"`
	Callee string   `json:"callee"`
	Prior  []string `json:"prior,omitempty"`
}

package api

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jobop/bard/internal/harness"
	"go.opentelemetry.io/otel/trace"
)

// Observation is the complete allowlist for live trace metadata.
type Observation struct {
	// Typed links to receipts from the same dispatcher, never arbitrary remote spans.
	Resume           string   `json:"resume,omitempty"`
	After            string   `json:"after,omitempty"`
	UpstreamDisabled bool     `json:"upstream_disabled,omitempty"`
	RecordedAt       int64    `json:"recorded_at,omitempty"` // Unix seconds, for retention only.
	Sources          []string `json:"sources,omitempty"`
	Sequence         int64    `json:"sequence,omitempty"`
	Session          string   `json:"session"`
	Harness          string   `json:"harness"`
	Kind             string   `json:"kind"`
	Trace            string   `json:"trace"`
	Span             string   `json:"span"`
	Parent           string   `json:"parent,omitempty"`
	Links            []string `json:"links,omitempty"`
}

// A script can order dispatches and receipts without publishing a session.
const ScriptHarness = "script"

const MaxObservations = 16384
const MaxLinks = 16

func (e Observation) Valid(node string) bool {
	if e.Resume != "" || e.After != "" {
		if e.Kind != "dispatch" || e.Sequence <= 0 || e.After == e.Resume {
			return false
		}
		if e.Resume != "" && !ValidCall(e.Resume) || e.After != "" && !ValidCall(e.After) {
			return false
		}
		if e.Resume == "" && strings.HasPrefix(e.After, e.Trace+"/") {
			return false
		}
	}
	if e.UpstreamDisabled && e.Kind != "open" {
		return false
	}
	if e.RecordedAt < 0 || e.RecordedAt > 253402300799 || len(e.Sources) > MaxLinks || len(e.Sources) > 0 && e.Kind != "open" {
		return false
	}
	for _, source := range e.Sources {
		t, s, ok := strings.Cut(source, "/")
		if !ok {
			return false
		}
		if _, err := trace.TraceIDFromHex(t); err != nil {
			return false
		}
		if _, err := trace.SpanIDFromHex(s); err != nil {
			return false
		}
	}
	if e.Sequence < 0 || e.Sequence > 1<<53-1 || e.Sequence != 0 && (e.Kind == "open" || len(e.Links) > 0) {
		return false
	}
	if !ValidID(e.Session) || !strings.HasPrefix(e.Session, node+"/") || len(e.Links) > MaxLinks {
		return false
	}
	if _, ok := harness.Lookup(e.Harness); !ok && !harness.External(e.Harness) && e.Harness != ScriptHarness {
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
	case "publish", "finish":
		if e.Sequence != 0 {
			return false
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

// A linked activation without a dispatch uses its own open span as its key.
type Invocation struct {
	// Handoff pins the verified source invocation of a standalone delivery.
	Handoff string `json:"handoff,omitempty"`
	// Keep the binding so expiry can drop just this source, even offline.
	HandoffSession string `json:"handoff_session,omitempty"`
	// Resume identifies the only parent allowed to continue this native session.
	Resume           string   `json:"resume,omitempty"`
	ParentCalls      []string `json:"parent_calls,omitempty"`
	UpstreamDisabled bool     `json:"upstream_disabled,omitempty"`
	ExpiresAt        int64    `json:"expires_at,omitempty"`
	Sources          []string `json:"sources,omitempty"`
	Caller           string   `json:"caller,omitempty"`
	Callee           string   `json:"callee"`
	Prior            []string `json:"prior,omitempty"`
}

// Expired applies to Bard-managed data. Native harness files have no Bard lease.
func (m Meta) Expired(now int64) bool { return m.ExpiresAt > 0 && m.ExpiresAt <= now }

// Active returns a copy-on-write view, including while the daemon is offline.
func (g Graph) Active(now int64) (Graph, int64) {
	var last, next int64
	deadline := func(at int64) {
		if at > 0 && at <= now {
			last = max(last, at)
		} else if at > 0 && (next == 0 || at < next) {
			next = at
		}
	}
	for _, m := range g.Sessions {
		deadline(m.ExpiresAt)
	}
	for _, c := range g.Calls {
		deadline(c.ExpiresAt)
	}
	if last == 0 {
		return g, next
	}
	expired := func(id string) bool { return g.Sessions[id].Expired(now) }
	g.Calls = maps.Clone(g.Calls)
	for key, c := range g.Calls {
		if c.ExpiresAt > 0 && c.ExpiresAt <= now || expired(c.Callee) {
			delete(g.Calls, key)
			continue
		}
		if expired(c.Caller) {
			c.Caller = ""
		}
		c.Prior = slices.DeleteFunc(slices.Clone(c.Prior), expired)
		c.Sources = slices.DeleteFunc(slices.Clone(c.Sources), expired)
		g.Calls[key] = c
	}
	g.Sessions = maps.Clone(g.Sessions)
	maps.DeleteFunc(g.Sessions, func(_ string, m Meta) bool { return m.Expired(now) })
	g.Version = Digest([]byte(g.Version + "/" + strconv.FormatInt(last, 10)))
	return g, next
}

// TrimObservations removes aged evidence in place from a private slice.
// A long-lived caller may still need its root as a join key for a new dispatch.
func TrimObservations(rows []Observation, cutoff int64) []Observation {
	if !slices.ContainsFunc(rows, func(e Observation) bool { return e.RecordedAt > 0 && e.RecordedAt <= cutoff }) {
		return rows
	}
	roots := map[string]bool{}
	for _, e := range rows {
		if (e.Kind == "dispatch" || e.Kind == "publish") && e.RecordedAt > cutoff {
			roots[e.Trace+"/"+e.Parent] = true
		}
	}
	return slices.DeleteFunc(rows, func(e Observation) bool {
		return e.RecordedAt > 0 && e.RecordedAt <= cutoff && !(e.Kind == "open" && roots[e.Trace+"/"+e.Span])
	})
}

// SameEvent compares payloads after matching the trace and span.
func (old Observation) SameEvent(e Observation) bool {
	return old.Resume == e.Resume && old.After == e.After && old.UpstreamDisabled == e.UpstreamDisabled && slices.Equal(old.Sources, e.Sources) && old.Sequence == e.Sequence && old.Session == e.Session && old.Kind == e.Kind && old.Parent == e.Parent && old.Harness == e.Harness && slices.Equal(old.Links, e.Links)
}

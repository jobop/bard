package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// A lifecycle delivery can reach any replica before its parent. Validate the
// envelope here and leave cross-event checks to the topology join.
type sdkEvent struct {
	discovery.Lifecycle
	Trace      string `json:"trace"`
	Span       string `json:"span"`
	Sequence   int64  `json:"sequence"`
	RecordedAt int64  `json:"recorded_at"`
}

func (s *Registry) sdkLifecycle(w http.ResponseWriter, r *http.Request, n, t string) {
	var req sdkEvent
	if !api.Decode(w, r, &req) {
		return
	}
	now := time.Now().Unix()
	e := api.Observation{Kind: req.Op, Session: n + "/" + req.Alias, Harness: req.Harness, Trace: req.Trace,
		Span: req.Span, Sequence: req.Sequence, RecordedAt: req.RecordedAt, After: req.After, Resume: req.Resume}
	sc := trace.SpanContextFromContext(propagation.TraceContext{}.Extract(context.Background(), req.Headers))
	if sc.IsValid() {
		if sc.TraceID().String() != e.Trace {
			http.Error(w, "trace mismatch", 400)
			return
		}
		e.Parent = sc.SpanID().String()
	} else if e.Kind != "open" || req.Headers.Get("traceparent") != "" {
		http.Error(w, "invalid traceparent", 400)
		return
	}
	bag := req.Headers.Get("baggage")
	if e.Kind == "open" {
		e.UpstreamDisabled = api.BaggageDisablesReads(bag)
		if e.Parent != "" {
			e.Span = discovery.ChildSpan(e)
		}
	}
	if len(bag) > 8192 || !api.Name.MatchString(req.Alias) || e.Kind == "publish" || !e.Valid(n) ||
		(e.Kind == "dispatch" || e.Kind == "receive") != (e.Sequence > 0) || e.RecordedAt <= 0 || e.RecordedAt > now+60 {
		http.Error(w, "invalid SDK event", 400)
		return
	}
	if e.RecordedAt <= now-s.cfg.CallTTLSeconds {
		http.Error(w, "SDK event expired", 410)
		return
	}
	e.RecordedAt = min(now, e.RecordedAt)
	key, reg := eventRecord(n, e)
	delivery := discovery.DeliveryFor(e, sc, bag)
	if e.Kind == "open" {
		delivery.MaxSessionUploadBytes = s.uploadLimit
	}
	s.registerStream(w, r, key, t, reg, 0, delivery)
}

// The control plane only receives a descriptor. The client must pin the
// returned Store to its own configuration before sending bytes or credentials.
func (s *Registry) sdkPrepare(w http.ResponseWriter, r *http.Request, n, t string) {
	var in struct {
		Alias, Harness, Description, Version, S3, Address string
		QueuedAt                                          int64 `json:"queued_at"`
		Revision                                          int64
		Size                                              int
		Metadata                                          api.Metadata
		Readers                                           []string
	}
	if !api.Decode(w, r, &in) {
		return
	}
	addr := in.Address
	locator := api.Meta{Retrieval: "http", Address: addr}
	if in.S3 != "" {
		if addr != "" {
			http.Error(w, "ambiguous Store locator", 400)
			return
		}
		addr = "s3"
		locator.Retrieval, locator.Address = "s3", in.S3
	}
	if !s.cfg.Publishes() || !s.acceptsArchive(t, locator) {
		http.Error(w, "requested Store publication not enabled", 403)
		return
	}
	if in.Size < 1 || in.Size > s.uploadLimit {
		http.Error(w, "upload limit exceeded", 413)
		return
	}
	now := time.Now().Unix()
	m := api.Meta{
		Harness: in.Harness, Provider: in.Harness, Version: in.Version, Count: 1,
		Revision: in.Revision, Size: in.Size, Format: "session-json",
		Description: in.Description, Metadata: in.Metadata, Readers: in.Readers,
		StartedAt: now, ExpiresAt: now + s.cfg.SessionTTLSeconds,
	}
	// Offline time counts toward the original Session retention limit.
	if in.QueuedAt != 0 {
		if in.QueuedAt <= now-s.cfg.SessionTTLSeconds {
			http.Error(w, "queued session expired", 410)
			return
		}
		m.StartedAt = min(now, in.QueuedAt)
		m.ExpiresAt = m.StartedAt + s.cfg.SessionTTLSeconds
	}
	if !api.Name.MatchString(in.Alias) || strings.HasPrefix(in.Alias, "otel-") || in.Revision < 1 || in.Revision > 1<<53-1 || !m.Valid() {
		http.Error(w, "invalid SDK metadata", 400)
		return
	}
	id := n + "/" + in.Alias
	ticket := map[string]any{"session": id, "meta": m, "store": addr, "max_bytes": s.uploadLimit}
	s.mu.Lock()
	old, ok := s.saved[t+"/"+id]
	s.mu.Unlock()
	// Changing a still-live Session's Store would break the CAS chain.
	if ok && !old.Meta.Expired(now) && (old.Meta.Address != locator.Address || old.Meta.Retrieval != locator.Retrieval) {
		http.Error(w, "untrusted Store for active Session", 409)
		return
	}
	if addr != "s3" && ok && !old.Meta.Expired(now) {
		ticket["base_version"] = old.Meta.Version
		ticket["base_revision"] = old.Meta.Revision
	}
	if addr == "s3" {
		m.Retrieval, m.Address, m.S3Blob = "s3", in.S3, true
		if !s.acceptsArchive(t, m) || len(m.Readers) > 0 {
			http.Error(w, "invalid S3 descriptor or readers", 400)
			return
		}
		// Only the publisher can look up its own previous revision for append or retry.
		if ok && !old.Meta.Expired(now) {
			if old.Meta.Address != in.S3 || old.Meta.Retrieval != "s3" || old.Meta.Revision > m.Revision {
				http.Error(w, "untrusted S3 location or stale revision", 409)
				return
			}
			ticket["previous"] = old.Meta
			if old.Meta.Revision == m.Revision {
				m.StartedAt, m.ExpiresAt = old.Meta.StartedAt, old.Meta.ExpiresAt
			}
		}
		ticket["meta"] = m
	}
	api.Reply(w, ticket)
}

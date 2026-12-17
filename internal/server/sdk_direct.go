package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// sdkLifecycle stores the ordering history in an ordinary registration, not
// in a second SDK-specific database. Isolate simultaneous traces and sessions
// even when they share a logical publisher with an existing daemon.
func (s *Registry) sdkLifecycle(w http.ResponseWriter, r *http.Request, n, t string) {
	var req struct {
		discovery.Lifecycle
		Invocation string
	}
	if !api.Decode(w, r, &req) {
		return
	}
	if !api.Name.MatchString(req.Alias) || req.Harness == "" {
		http.Error(w, "invalid SDK identity", 400)
		return
	}
	cfg := api.Config{Node: n, Namespace: t}
	id := n + "/" + req.Alias
	buf := discovery.New(cfg)
	var result any
	var traceID string
	var err error
	switch req.Op {
	case "recover":
		if !api.ValidCall(req.Invocation) {
			http.Error(w, "invalid recovery anchor", 400)
			return
		}
		traceID, _, _ = strings.Cut(req.Invocation, "/")
	case "open":
		var first discovery.Delivery
		first, err = buf.Lifecycle(req.Lifecycle)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		traceID, _, _ = strings.Cut(first.Span, "/")
		result = first
	case "dispatch", "receive", "finish":
		sc := trace.SpanContextFromContext(propagation.TraceContext{}.Extract(r.Context(), req.Headers))
		if !sc.IsValid() {
			http.Error(w, "missing or invalid traceparent", 400)
			return
		}
		traceID = sc.TraceID().String()
	default:
		http.Error(w, "invalid lifecycle operation", 400)
		return
	}
	stream := api.Digest([]byte("bard.direct/v1/" + id + "/" + req.Harness + "/" + traceID))
	key := n + "/" + stream
	stripe, _ := strconv.ParseUint(stream[:2], 16, 8)
	lock := &s.sdkLocks[int(stripe)%len(s.sdkLocks)]
	lock.Lock()
	defer lock.Unlock()
	now := time.Now()
	s.mu.Lock()
	old := s.nodes[t+"/"+key]
	s.mu.Unlock()
	base := int64(0)
	if old.until.After(now) {
		base = old.Stamp
		buf, err = discovery.RestoreStream(cfg, id, req.Harness, traceID, old.Observations, now.Unix()-s.cfg.CallTTLSeconds)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
	}
	switch {
	case req.Op == "recover":
		if s.shared != nil && !s.shared.synced() {
			http.Error(w, "registry not synchronized", 503)
			return
		}
		q := api.Recovery{Session: id, Harness: req.Harness, Anchor: req.Invocation}
		if !q.Valid(n) {
			http.Error(w, "invalid recovery request", 403)
			return
		}
		rows, e := s.activationRows(n, t, q)
		if e != nil {
			recoveryError(w, e)
			return
		}
		err = buf.ImportActivation(q, rows)
		result = true
	case result == nil || base != 0:
		result, err = buf.Lifecycle(req.Lifecycle)
	}
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	events, changed := buf.Snapshot()
	if !changed {
		api.Reply(w, result)
		return
	}
	reg := api.Registration{Observations: events, Stamp: max(now.UnixMicro(), base+1)}
	if data, e := json.Marshal(reg); e != nil || len(data) > api.MaxRegistration {
		http.Error(w, "SDK history too large", 413)
		return
	}
	s.registerStream(w, r, key, t, reg, base, result)
}

// The control plane only receives a descriptor. The client must pin the
// returned Store to its own configuration before sending bytes or credentials.
func (s *Registry) sdkPrepare(w http.ResponseWriter, r *http.Request, n, t string) {
	var in struct {
		Alias, Harness, Description, Version string
		Revision                             int64
		Size                                 int
		Metadata                             api.Metadata
		Readers                              []string
	}
	if !api.Decode(w, r, &in) {
		return
	}
	addr := s.cfg.Archives[t]
	if !s.cfg.Publishes() || addr == "" || addr == "s3" || addr == "embedded" {
		http.Error(w, "HTTP Store publication not enabled", 403)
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
	if !api.Name.MatchString(in.Alias) || strings.HasPrefix(in.Alias, "otel-") || in.Revision < 1 || in.Revision > 1<<53-1 || !m.Valid() {
		http.Error(w, "invalid SDK metadata", 400)
		return
	}
	api.Reply(w, map[string]any{"session": n + "/" + in.Alias, "meta": m, "store": addr, "max_bytes": s.uploadLimit})
}

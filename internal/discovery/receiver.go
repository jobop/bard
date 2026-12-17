// Package discovery reduces local OTLP spans to bounded, typed observations.
package discovery

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jobop/bard/internal/api"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/otlpreceiver"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"
)

type Buffer struct {
	wake        chan struct{}
	policy      int64
	starts      map[string]int64
	Recovered   bool // Set on startup before the receiver is exposed.
	path, scope string
	sources     map[string]string
	unsaved     bool
	shell       shellWindow
	remote      map[string]bool
	calls       map[string]api.Invocation
	bindings    []Binding
	mu          sync.Mutex
	cfg         api.Config
	eventKeys   map[string]bool
	events      []api.Observation
	dirty       bool
}

func New(c api.Config) *Buffer                                        { return &Buffer{cfg: c, wake: make(chan struct{}, 1)} }
func (b *Buffer) GetExtensions() map[component.ID]component.Component { return nil }

func (b *Buffer) Start(ctx context.Context) (component.Component, error) {
	addr, err := netip.ParseAddrPort(b.cfg.OTLPListen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return nil, fmt.Errorf("otlpListen requires a loopback IP and port")
	}
	f := otlpreceiver.NewFactory()
	cfg := f.CreateDefaultConfig().(*otlpreceiver.Config)
	cfg.GRPC = nil
	cfg.HTTP.ServerConfig.Endpoint = addr.String()
	cfg.HTTP.ServerConfig.ReadHeaderTimeout = 5 * time.Second
	cfg.HTTP.ServerConfig.MaxRequestBodySize = 4 << 20
	sink, err := consumer.NewTraces(b.consume)
	if err != nil {
		return nil, err
	}
	set := receiver.Settings{ID: component.NewID(f.Type()), TelemetrySettings: component.TelemetrySettings{
		Logger: zap.NewNop(), TracerProvider: tracenoop.NewTracerProvider(), MeterProvider: noop.NewMeterProvider(), Resource: pcommon.NewResource()}}
	r, err := f.CreateTraces(ctx, set, cfg, sink)
	if err != nil {
		return nil, err
	}
	// The OTLP factory shares one HTTP receiver for this config pointer.
	logs, err := consumer.NewLogs(b.consumeLogs)
	if err != nil {
		return nil, err
	}
	if _, err = f.CreateLogs(ctx, set, cfg, logs); err != nil {
		return nil, err
	}
	return r, r.Start(ctx, b)
}

func (b *Buffer) Snapshot() ([]api.Observation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.promote()
	dirty := b.dirty
	b.dirty = false
	return slices.Clone(b.events), dirty
}

func (b *Buffer) consume(_ context.Context, t ptrace.Traces) error {
	rs := t.ResourceSpans()
	for i := 0; i < rs.Len(); i++ {
		ss := rs.At(i).ScopeSpans()
		for j := 0; j < ss.Len(); j++ {
			scope := ss.At(j)
			if scope.Scope().Name() != "bard.discovery" {
				continue
			}
			spans := scope.Spans()
			for k := 0; k < spans.Len(); k++ {
				b.observe(spans.At(k))
			}
		}
	}
	return b.Flush()
}

func (b *Buffer) observe(s ptrace.Span) {
	if !strings.HasPrefix(s.Name(), "bard.") {
		return
	}
	h, ok := s.Attributes().Get("bard.harness")
	if !ok {
		return
	}
	id, ok := s.Attributes().Get("gen_ai.conversation.id")
	if !ok {
		return
	}
	native := id.Str()
	if native == "" || len(native) > 256 {
		return
	}
	alias := nativeAlias(h.Str(), native)
	for a, spec := range b.cfg.Sessions {
		if spec.Harness == h.Str() && spec.NativeID == native {
			alias = a
			break
		}
	}
	e := api.Observation{Kind: strings.TrimPrefix(s.Name(), "bard."), Harness: h.Str(), Session: b.cfg.Node + "/" + alias, Trace: s.TraceID().String(), Span: s.SpanID().String()}
	// An exporter replay must keep its original deadline even after eviction.
	if at := s.StartTimestamp().AsTime().Unix(); at > 0 {
		e.RecordedAt = min(at, time.Now().Unix())
	}
	if load, ok := s.Attributes().Get(api.LoadUpstreamKey); ok && e.Kind == "open" && load.Type() == pcommon.ValueTypeBool {
		e.UpstreamDisabled = !load.Bool()
	}
	if seq, ok := s.Attributes().Get("bard.sequence"); ok {
		e.Sequence = seq.Int()
	}
	if !s.ParentSpanID().IsEmpty() {
		e.Parent = s.ParentSpanID().String()
	}
	if s.Links().Len() > api.MaxLinks {
		return
	}
	for i := 0; i < s.Links().Len(); i++ {
		l := s.Links().At(i)
		if kind, ok := l.Attributes().Get("bard.link"); ok {
			if e.Kind != "dispatch" {
				return
			}
			ref := l.TraceID().String() + "/" + l.SpanID().String()
			switch kind.Str() {
			case "resume":
				if e.Resume != "" {
					return
				}
				e.Resume = ref
			case "after":
				if e.After != "" {
					return
				}
				e.After = ref
			default:
				return
			}
			continue
		}
		if l.TraceID() != s.TraceID() {
			continue
		}
		if e.Kind == "open" {
			e.Sources = append(e.Sources, l.TraceID().String()+"/"+l.SpanID().String())
			// A publication carried as both parent and link continues the
			// trace without turning the publisher into a dispatch.
			if l.SpanID() == s.ParentSpanID() {
				e.Parent = ""
			}
		} else {
			e.Links = append(e.Links, l.SpanID().String())
		}
	}
	if !e.Valid(b.cfg.Node) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.record(e, native)
}
func (b *Buffer) record(e api.Observation, native string) {
	if b.eventKeys == nil {
		b.eventKeys = make(map[string]bool, len(b.events))
		for _, old := range b.events {
			b.eventKeys[old.Trace+"/"+old.Span] = true
		}
	}
	key := e.Trace + "/" + e.Span
	if b.eventKeys[key] {
		return
	}
	if len(b.events) == api.MaxObservations {
		// Reorder only under pressure. Normal appends stay cheap on the wire.
		if e.Kind == "dispatch" {
			for i, old := range b.events {
				if old.Kind == "open" && old.Trace == e.Trace && old.Session == e.Session && old.Span == e.Parent {
					copy(b.events[i:], b.events[i+1:])
					b.events[len(b.events)-1] = old
					break
				}
			}
		}
		b.evict(e)
	}
	b.eventKeys[key] = true
	if e.Kind == "open" {
		b.shell.changed = true
		if e.Parent != "" || len(e.Sources) != 0 {
			b.notify()
		}
	}
	b.remember(e, native)
	if e.RecordedAt == 0 {
		e.RecordedAt = time.Now().Unix()
	}
	b.unsaved = true
	b.events = append(b.events, e)
	b.dirty = true
}

// Changes coalesces new delegations. Ordinary shell commands never wake the reporter.
func (b *Buffer) Changes() <-chan struct{} { return b.wake }

func (b *Buffer) notify() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// RecentOpen only controls how long a lookup may wait. The registry remains
// responsible for matching the exact invocation and filtering its sources.
func (b *Buffer) RecentOpen(key string) bool {
	trace, span, ok := strings.Cut(key, "/")
	if !ok || span == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	since := time.Now().Unix() - 10
	for i := len(b.events) - 1; i >= 0; i-- {
		e := &b.events[i]
		if e.Kind == "open" && e.RecordedAt >= since && e.Trace == trace &&
			(e.Parent == span || e.Parent == "" && len(e.Sources) > 0 && e.Span == span) {
			return true
		}
	}
	return false
}

func nativeAlias(h, native string) string {
	return "otel-" + api.Digest([]byte(h + "\x00" + native))[:32]
}

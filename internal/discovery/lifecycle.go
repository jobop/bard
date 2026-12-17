package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Lifecycle is shared by daemon and direct SDK entry points. Allocate sequence
// numbers, so concurrent language bindings use one ordering domain per open.
type Lifecycle struct {
	Op      string                 `json:"op"`
	Alias   string                 `json:"alias"`
	Harness string                 `json:"harness"`
	Headers propagation.MapCarrier `json:"headers,omitempty"`
	After   string                 `json:"after,omitempty"`
	Resume  string                 `json:"resume,omitempty"`
}
type Delivery struct {
	Session    string                 `json:"session"`
	Span       string                 `json:"span"`
	Invocation string                 `json:"invocation,omitempty"`
	Headers    propagation.MapCarrier `json:"headers"`
}

func randomID(size int) string {
	b := make([]byte, size)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (b *Buffer) Lifecycle(req Lifecycle) (Delivery, error) {
	var result Delivery
	carrier := propagation.MapCarrier{}
	for key, value := range req.Headers {
		key = strings.ToLower(key)
		if _, ok := carrier[key]; ok {
			return result, fmt.Errorf("ambiguous propagation header")
		}
		carrier[key] = value
	}
	req.Headers = carrier
	tc := propagation.TraceContext{}
	sc := trace.SpanContextFromContext(tc.Extract(context.Background(), req.Headers))
	e := api.Observation{Kind: req.Op, Harness: req.Harness, Session: b.SDKSession(req.Harness, req.Alias), Span: randomID(8), After: req.After, Resume: req.Resume, RecordedAt: time.Now().Unix()}
	native := ""
	if b.cfg.AutoPublish[req.Harness].JSONL != nil {
		native = req.Alias
	}
	if sc.IsValid() {
		e.Trace = sc.TraceID().String()
		e.Parent = sc.SpanID().String()
	} else if req.Headers.Get("traceparent") != "" || req.Op != "open" {
		return result, fmt.Errorf("invalid traceparent")
	} else {
		e.Trace = randomID(16)
	}
	bag := req.Headers.Get("baggage")
	if len(bag) > 8192 {
		return result, fmt.Errorf("oversized baggage")
	}
	if req.Op == "open" {
		e.UpstreamDisabled = api.BaggageDisablesReads(bag)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Redelivery of the same dispatch is the same activation on this daemon.
	// A deliberate retry needs a fresh dispatch span.
	if req.Op == "open" && e.Parent != "" {
		// Different replicas receiving the same delivery must report the
		// same child span, otherwise the registry rejects an ambiguous join.
		e.Span = api.Digest([]byte("bard.sdk.open\x00" + e.Trace + "/" + e.Parent + "\x00" + e.Session + "\x00" + e.Harness))[:16]
		for _, old := range b.events {
			if old.Kind != "open" || old.Trace != e.Trace || old.Parent != e.Parent {
				continue
			}
			if old.Session != e.Session || old.Harness != e.Harness || old.UpstreamDisabled != e.UpstreamDisabled {
				return result, fmt.Errorf("conflicting delivery for dispatch")
			}
			return delivery(old, sc, bag), nil
		}
	}
	if req.Op != "open" {
		expected := "open"
		if req.Op == "receive" {
			expected = "dispatch"
		}
		var parent *api.Observation
		for i := range b.events {
			old := &b.events[i]
			if old.Trace == e.Trace && old.Session == e.Session && old.Harness == e.Harness && old.Span == e.Parent && old.Kind == expected {
				parent = old
				break
			}
		}
		if parent == nil {
			return result, fmt.Errorf("unknown local activation or dispatch")
		}
		if req.Op == "finish" || req.Op == "dispatch" {
			for _, old := range b.events {
				if old.Kind == "finish" && old.Parent == e.Parent && old.Trace == e.Trace && old.Session == e.Session {
					if req.Op == "dispatch" {
						return result, fmt.Errorf("activation already finished")
					}
					return delivery(old, sc, bag), nil
				}
			}
		}
		if req.Op == "dispatch" || req.Op == "receive" {
			// The caller's counter only advances at dispatch and actual receipt.
			for _, old := range b.events {
				if old.Trace != e.Trace || old.Session != e.Session {
					continue
				}
				if req.Op == "receive" && old.Kind == "receive" && old.Parent == e.Parent {
					return delivery(old, sc, bag), nil
				}
				e.Sequence = max(e.Sequence, old.Sequence)
			}
			e.Sequence++
		}
	}
	if !e.Valid(b.cfg.Node) {
		return result, fmt.Errorf("invalid lifecycle event")
	}
	b.record(e, native)
	b.notify()
	return delivery(e, sc, bag), nil
}

func delivery(e api.Observation, sc trace.SpanContext, bag string) Delivery {
	tid, _ := trace.TraceIDFromHex(e.Trace)
	sid, _ := trace.SpanIDFromHex(e.Span)
	span := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: sc.TraceFlags(), TraceState: sc.TraceState()})
	headers := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(trace.ContextWithSpanContext(context.Background(), span), headers)
	if bag != "" {
		headers.Set("baggage", bag)
	}
	result := Delivery{Session: e.Session, Span: e.Trace + "/" + e.Span, Headers: headers}
	if e.Kind == "open" && e.Parent != "" {
		result.Invocation = e.Trace + "/" + e.Parent
	}
	return result
}

func (b *Buffer) SDKSession(h, alias string) string {
	if b.cfg.AutoPublish[h].JSONL != nil {
		alias = nativeAlias(h, alias)
	}
	return b.cfg.Node + "/" + alias
}

// ImportActivation only installs verified directory events, never arbitrary
// observations supplied by a caller. Validate the full merge before mutating.
func (b *Buffer) ImportActivation(q api.Recovery, rows []api.Observation) error {
	if !q.Valid(b.cfg.Node) || len(rows) == 0 || len(rows) > api.MaxObservations {
		return fmt.Errorf("invalid activation recovery")
	}
	for _, e := range rows {
		if !e.Valid(b.cfg.Node) {
			return fmt.Errorf("invalid recovery event")
		}
	}
	if selected, err := q.Select(rows, 0); err != nil || len(selected) != len(rows) {
		return fmt.Errorf("unexpected activation scope")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	trace, _, _ := strings.Cut(q.Anchor, "/")
	local := map[string]api.Observation{}
	for _, e := range b.events {
		if e.Trace == trace {
			local[e.Span] = e
			rows = append(rows, e)
		}
	}
	merged, err := q.Select(rows, 0)
	if err != nil {
		return err
	}
	var missing []api.Observation
	for _, e := range merged {
		if old, ok := local[e.Span]; ok {
			if !old.SameEvent(e) {
				return fmt.Errorf("local activation conflict")
			}
		} else {
			missing = append(missing, e)
		}
	}
	if len(b.events)+len(missing) > api.MaxObservations {
		return fmt.Errorf("insufficient activation history capacity")
	}
	for _, e := range missing {
		b.record(e, "")
	}
	if len(missing) > 0 {
		b.notify()
	}
	return nil
}

// RestoreStream loads an immutable registration into a request-local buffer.
// It must never mutate the directory's backing slice or drop old receipts to
// admit a new event at the observation limit.
func RestoreStream(cfg api.Config, session, harness, traceID string, events []api.Observation, cutoff int64) (*Buffer, error) {
	b := New(cfg)
	for _, e := range events {
		if e.Session != session || e.Harness != harness || e.Trace != traceID || !e.Valid(cfg.Node) {
			return nil, fmt.Errorf("unexpected SDK stream")
		}
		b.events = append(b.events, e)
	}
	b.events = api.TrimObservations(b.events, cutoff)
	if len(b.events) >= api.MaxObservations {
		return nil, fmt.Errorf("SDK event capacity reached")
	}
	return b, nil
}

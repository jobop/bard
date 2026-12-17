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

// Lifecycle is the local SDK contract. Only the daemon allocates sequence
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
	e := api.Observation{Kind: req.Op, Harness: req.Harness, Session: b.cfg.Node + "/" + req.Alias, Span: randomID(8), After: req.After, Resume: req.Resume, RecordedAt: time.Now().Unix()}
	native := ""
	if b.cfg.AutoPublish[req.Harness].JSONL != nil {
		native = req.Alias
		e.Session = b.cfg.Node + "/" + nativeAlias(req.Harness, native)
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

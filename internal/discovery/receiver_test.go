package discovery

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/jobop/bard/internal/api"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func TestReceiver(t *testing.T) {
	b := New(api.Config{Node: "n", OTLPListen: "0.0.0.0:4318", Sessions: map[string]api.Spec{"local": {Harness: "pi", NativeID: "id"}}})
	if _, e := b.Start(context.Background()); e == nil {
		t.Fatal("public listener")
	}
	tr := ptrace.NewTraces()
	scope := tr.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty()
	s := scope.Spans().AppendEmpty()
	s.SetName("bard.open")
	s.SetTraceID(pcommon.TraceID{1})
	s.SetSpanID(pcommon.SpanID{2})
	s.Attributes().PutStr("gen_ai.conversation.id", "id")
	s.Attributes().PutStr("bard.harness", "pi")
	s.Attributes().PutStr("ai.prompt", "secret")
	b.consume(context.Background(), tr)
	if _, dirty := b.Snapshot(); dirty {
		t.Fatal("accepted unrelated scope")
	}
	scope.Scope().SetName("bard.discovery")
	b.consume(context.Background(), tr)
	rows, dirty := b.Snapshot()
	if !dirty || len(rows) != 1 || rows[0].Session != "n/local" {
		t.Fatal(rows)
	}
	b.consume(context.Background(), tr)
	if _, dirty = b.Snapshot(); dirty {
		t.Fatal("duplicate")
	}
	s.SetName("bard.dispatch")
	s.SetParentSpanID(s.SpanID())
	for i := 1; i <= api.MaxObservations+1; i++ {
		var id pcommon.SpanID
		binary.BigEndian.PutUint64(id[:], uint64(i))
		s.SetSpanID(id)
		b.observe(s)
	}
	rows, _ = b.Snapshot()
	if len(rows) != api.MaxObservations || rows[len(rows)-2].Kind != "open" {
		t.Fatal("lost active caller")
	}
}

func TestProtectRemoteDelegation(t *testing.T) {
	b := New(api.Config{})
	b.Confirm(map[string]api.Invocation{"t/d": {Caller: "a/x", Callee: "b/y"}})
	b.events = []api.Observation{{Kind: "open", Trace: "t", Span: "root"}, {Kind: "dispatch", Trace: "t", Span: "d"}, {Kind: "receive", Trace: "t", Span: "r", Parent: "d"}}
	for len(b.events) < api.MaxObservations {
		b.events = append(b.events, api.Observation{Kind: "dispatch", Trace: "t", Span: "shell"})
	}
	b.evict(api.Observation{})
	if len(b.events) != api.MaxObservations-1 || b.events[1].Span != "d" || b.events[2].Span != "r" {
		t.Fatal("lost confirmed remote delegation")
	}
}

func TestOnlyRecentLocalOpensAllowWaiting(t *testing.T) {
	b := New(api.Config{Node: "worker"})
	const tr = "11111111111111111111111111111111"
	const span = "aaaaaaaaaaaaaaaa"
	b.record(api.Observation{Kind: "open", Trace: tr, Span: "bbbbbbbbbbbbbbbb", Parent: span}, "native")
	b.record(api.Observation{Kind: "open", Trace: tr, Span: "cccccccccccccccc", Parent: "dddddddddddddddd", RecordedAt: 1}, "old")
	if !b.RecentOpen(tr+"/"+span) || b.RecentOpen(tr+"/dddddddddddddddd") || b.RecentOpen("other/"+span) || b.RecentOpen(tr+"/bbbbbbbbbbbbbbbb") {
		t.Fatal("recent opens must match both trace and dispatch")
	}
	if len(b.Changes()) != 1 {
		t.Fatal("a burst of opens should produce one wake-up")
	}
}

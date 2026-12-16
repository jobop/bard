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

func TestContinuationLinkTypes(t *testing.T) {
	b := New(api.Config{Node: "n"})
	span := ptrace.NewSpan()
	span.SetName("bard.dispatch")
	span.SetTraceID(pcommon.TraceID{2})
	span.SetSpanID(pcommon.SpanID{3})
	span.SetParentSpanID(pcommon.SpanID{4})
	span.Attributes().PutStr("gen_ai.conversation.id", "controller")
	span.Attributes().PutStr("bard.harness", "script")
	span.Attributes().PutInt("bard.sequence", 1)
	for i, name := range []string{"resume", "after", ""} {
		link := span.Links().AppendEmpty()
		link.SetTraceID(pcommon.TraceID{1})
		link.SetSpanID(pcommon.SpanID{byte(i + 1)})
		if name != "" {
			link.Attributes().PutStr("bard.link", name)
		}
	}
	b.observe(span)
	rows, _ := b.Snapshot()
	if len(rows) != 1 || rows[0].Resume != "01000000000000000000000000000000/0100000000000000" || rows[0].After != "01000000000000000000000000000000/0200000000000000" || len(rows[0].Links) > 0 {
		t.Fatal(rows)
	}
}

func TestStandaloneHandoffLink(t *testing.T) {
	span := ptrace.NewSpan()
	span.SetName("bard.dispatch")
	span.SetTraceID(pcommon.TraceID{2})
	span.SetSpanID(pcommon.SpanID{3})
	span.SetParentSpanID(pcommon.SpanID{4})
	span.Attributes().PutStr("gen_ai.conversation.id", "controller")
	span.Attributes().PutStr("bard.harness", "script")
	span.Attributes().PutInt("bard.sequence", 1)
	link := span.Links().AppendEmpty()
	link.SetTraceID(pcommon.TraceID{1})
	link.SetSpanID(pcommon.SpanID{5})
	link.Attributes().PutStr("bard.link", "after")
	b := New(api.Config{Node: "n"})
	b.observe(span)
	rows, _ := b.Snapshot()
	if len(rows) != 1 || rows[0].Resume != "" || rows[0].After != "01000000000000000000000000000000/0500000000000000" {
		t.Fatal(rows)
	}
	link.SetTraceID(pcommon.TraceID{2})
	b = New(api.Config{Node: "n"})
	b.observe(span)
	if rows, _ := b.Snapshot(); len(rows) != 0 {
		t.Fatal("accepted same-trace standalone delivery", rows)
	}
	link.SetTraceID(pcommon.TraceID{1})
	link.CopyTo(span.Links().AppendEmpty())
	b.observe(span)
	if rows, _ := b.Snapshot(); len(rows) != 0 {
		t.Fatal("accepted duplicate delivery", rows)
	}
}

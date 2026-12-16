package server

import (
	"github.com/jobop/bard/internal/api"
	"slices"
	"testing"
)

func TestCausalJoin(t *testing.T) {
	events := []api.Observation{
		{Session: "a/x", Kind: "open", Span: "root"},
		{Session: "a/x", Kind: "dispatch", Span: "first", Parent: "root"},
		{Session: "b/y", Kind: "open", Span: "child", Parent: "first"},
		{Session: "a/x", Kind: "receive", Span: "result", Parent: "first"},
		{Session: "a/x", Kind: "dispatch", Span: "next", Parent: "root", Links: []string{"result"}},
		{Session: "b/z", Kind: "open", Span: "second", Parent: "next"},
	}
	for i := range events {
		events[i].Harness = "pi"
		events[i].Trace = "test"
	}
	graph := func() api.Graph {
		g := api.Graph{Sessions: map[string]api.Meta{}}
		rev := slices.Clone(events)
		slices.Reverse(rev)
		discover(&g, rev)
		return g
	}
	g := graph()
	if len(g.Calls) != 2 || !slices.Equal(g.Calls["test/next"].Prior, []string{"b/y"}) || g.Sessions["b/z"].Readable {
		t.Fatal(g)
	}
	events[4].Links = nil
	if len(graph().Calls["test/next"].Prior) != 0 {
		t.Fatal("inferred from ordering")
	}
	events[4].Links = []string{"result"}
	events[3].Session = "other/y"
	if len(graph().Calls["test/next"].Prior) != 0 {
		t.Fatal("accepted foreign receipt")
	}
	events[2].Trace = "other"
	if len(graph().Calls) != 1 {
		t.Fatal("joined unrelated traces")
	}
}

func TestConfirmationScope(t *testing.T) {
	rows := []api.Observation{
		{Trace: "t", Kind: "open", Session: "a/root"},
		{Trace: "t", Kind: "open", Session: "a/local", Parent: "local"},
		{Trace: "t", Kind: "open", Session: "b/child", Parent: "d"},
		{Trace: "t", Kind: "open", Session: "b/child", Parent: "d"},
		{Trace: "other", Kind: "open", Session: "b/other", Parent: "d"},
	}
	if hints, private := unmatchedParents(rows, "a"); !private || !slices.Equal(hints, []string{"t/d"}) {
		t.Fatal("incorrect confirmation scope")
	}
	rows = append(rows, api.Observation{Kind: "dispatch", Trace: "t", Span: "d"})
	if hints, _ := unmatchedParents(rows, "a"); len(hints) != 0 {
		t.Fatal("already confirmed")
	}
}

func TestScriptReceiptGatesReview(t *testing.T) {
	const traceID = "0123456789abcdef0123456789abcdef"
	events := []api.Observation{
		{Session: "a/driver", Kind: "open", Span: "1111111111111111"},
		{Session: "a/driver", Kind: "dispatch", Span: "2222222222222222", Parent: "1111111111111111", Sequence: 1},
		{Session: "a/author", Kind: "open", Span: "3333333333333333", Parent: "2222222222222222"},
		{Session: "a/driver", Kind: "receive", Span: "4444444444444444", Parent: "2222222222222222", Sequence: 2},
		{Session: "a/driver", Kind: "dispatch", Span: "5555555555555555", Parent: "1111111111111111", Sequence: 3},
		{Session: "b/review", Kind: "open", Span: "6666666666666666", Parent: "5555555555555555"},
	}
	for i := range events {
		e := &events[i]
		e.Trace, e.Harness = traceID, "pi"
		if e.Session == "a/driver" {
			e.Harness = api.ScriptHarness
		}
		if !e.Valid(e.Session[:1]) {
			t.Fatal("invalid observation", *e)
		}
	}
	check := func(want []string) {
		t.Helper()
		g := api.Graph{Sessions: map[string]api.Meta{}}
		// Network arrival order must not decide the result.
		rows := slices.Clone(events)
		slices.Reverse(rows)
		discover(&g, rows)
		review := g.Calls[traceID+"/"+events[4].Span]
		driver := g.Sessions[review.Caller]
		if review.Caller != "a/driver" || review.Callee != "b/review" || !slices.Equal(review.Prior, want) ||
			driver.Harness != api.ScriptHarness || driver.Readable || driver.Retrieval != "observed" {
			t.Fatalf("unexpected review %+v, driver %+v", review, driver)
		}
	}
	check([]string{"a/author"})
	events[3].Sequence, events[4].Sequence = 3, 2
	check(nil)
}

func TestLinkedRootKeepsItsOwnReadPolicy(t *testing.T) {
	events := []api.Observation{
		{Trace: "b", Span: "root", Kind: "open", Session: "a/source"},
		{Trace: "b", Span: "send", Kind: "publish", Session: "a/source", Parent: "root"},
		{Trace: "b", Span: "1", Kind: "open", Session: "b/shared", Sources: []string{"b/send"}, UpstreamDisabled: true},
		{Trace: "b", Span: "2", Kind: "open", Session: "b/shared", Sources: []string{"b/send"}},
	}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, events)
	if len(g.Calls) != 2 || !g.Calls["b/1"].UpstreamDisabled || g.Calls["b/2"].UpstreamDisabled {
		t.Fatal(g.Calls)
	}
	if g.Calls["b/2"].Covers(g.Calls["b/1"]) {
		t.Fatal("archive confirmation lost read restriction")
	}
}

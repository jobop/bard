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

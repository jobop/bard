package server

import (
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestSequenceUsesOnlyCompletedDelegations(t *testing.T) {
	rows := []api.Observation{
		{Session: "a/x", Kind: "open", Span: "root"},
		{Session: "a/x", Kind: "dispatch", Span: "first", Parent: "root", Sequence: 1},
		{Session: "b/y", Kind: "open", Span: "child", Parent: "first"},
		{Session: "a/x", Kind: "dispatch", Span: "parallel", Parent: "root", Sequence: 2},
		{Session: "b/p", Kind: "open", Span: "peer", Parent: "parallel"},
		{Session: "a/x", Kind: "receive", Span: "receipt", Parent: "first", Sequence: 3},
		{Session: "a/x", Kind: "dispatch", Span: "shell", Parent: "root", Sequence: 4},
		{Session: "a/x", Kind: "receive", Span: "noise", Parent: "shell", Sequence: 5},
		{Session: "a/x", Kind: "dispatch", Span: "later", Parent: "root", Sequence: 2048},
		{Session: "c/z", Kind: "open", Span: "last", Parent: "later"},
		{Session: "a/x", Kind: "receive", Span: "late", Parent: "parallel", Sequence: 2049},
		{Session: "a/x", Kind: "open", Span: "other"},
		{Session: "a/x", Kind: "dispatch", Span: "reuse", Parent: "other", Sequence: 2050},
		{Session: "c/q", Kind: "open", Span: "again", Parent: "reuse"},
	}
	for i := range rows {
		rows[i].Harness = "pi"
		rows[i].Trace = "trace"
	}
	slices.Reverse(rows)
	check := func(events []api.Observation) api.Graph {
		t.Helper()
		g := api.Graph{Sessions: map[string]api.Meta{}}
		discover(&g, events)
		if !slices.Equal(g.Calls["trace/later"].Prior, []string{"b/y"}) {
			t.Fatal(g.Calls)
		}
		return g
	}
	live := check(rows)
	if len(live.Calls) != 4 || len(live.Calls["trace/parallel"].Prior) != 0 || len(live.Calls["trace/reuse"].Prior) != 0 {
		t.Fatal(live.Calls)
	}
	archive := check(related("c/z", rows))
	if len(archive.Calls) != 2 {
		t.Fatal(archive.Calls)
	}
}

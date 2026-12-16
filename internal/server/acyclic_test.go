package server

import (
	"maps"
	"math/rand"
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestInvocationCyclesAndReentry(t *testing.T) {
	rows := []api.Observation{
		// Re-entering A is valid when it has a new open span.
		{Kind: "open", Session: "n/a", Span: "a1"},
		{Kind: "dispatch", Session: "n/a", Span: "ab", Parent: "a1"},
		{Kind: "open", Session: "n/b", Span: "b1", Parent: "ab"},
		{Kind: "dispatch", Session: "n/b", Span: "ba", Parent: "b1"},
		{Kind: "open", Session: "n/a", Span: "a2", Parent: "ba"},
		// A cycle through a dispatch and a publication.
		{Kind: "open", Session: "n/x", Span: "x", Sources: []string{"t/pub"}},
		{Kind: "dispatch", Session: "n/x", Span: "xy", Parent: "x"},
		{Kind: "open", Session: "n/y", Span: "y", Parent: "xy"},
		{Kind: "publish", Session: "n/y", Span: "pub", Parent: "y"},
		// A cycle made solely of invalid parent pointers.
		{Kind: "open", Session: "n/e", Span: "e", Parent: "fe"},
		{Kind: "dispatch", Session: "n/e", Span: "ef", Parent: "e"},
		{Kind: "open", Session: "n/f", Span: "f", Parent: "ef"},
		{Kind: "dispatch", Session: "n/f", Span: "fe", Parent: "f"},
		// Conflicting legacy receipts each claim the other finished first.
		{Kind: "dispatch", Session: "n/a", Span: "one", Parent: "a1", Links: []string{"r2"}},
		{Kind: "open", Session: "n/one", Span: "u", Parent: "one"},
		{Kind: "receive", Session: "n/a", Span: "r1", Parent: "one"},
		{Kind: "dispatch", Session: "n/a", Span: "two", Parent: "a1", Links: []string{"r1"}},
		{Kind: "open", Session: "n/two", Span: "v", Parent: "two"},
		{Kind: "receive", Session: "n/a", Span: "r2", Parent: "two"},
	}
	for i := range rows {
		rows[i].Trace, rows[i].Harness = "t", "pi"
	}
	rows = append(rows, rows...)
	rng := rand.New(rand.NewSource(71))
	for range 50 {
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		g := api.Graph{Sessions: map[string]api.Meta{}}
		discover(&g, rows)
		if got := slices.Sorted(maps.Keys(g.Calls)); !slices.Equal(got, []string{"t/ab", "t/ba"}) {
			t.Fatal(got)
		}
	}
}

func TestMixedTraceLinks(t *testing.T) {
	rows := []api.Observation{
		{Kind: "open", Session: "n/a", Span: "a", Trace: "current"},
		{Kind: "publish", Session: "n/a", Span: "p", Parent: "a", Trace: "current"},
		{Kind: "open", Session: "n/b", Span: "a", Trace: "other"},
		{Kind: "publish", Session: "n/b", Span: "p", Parent: "a", Trace: "other"},
		{Kind: "open", Session: "n/c", Span: "c", Trace: "current", Sources: []string{"other/p", "current/p"}},
		{Kind: "open", Session: "n/d", Span: "d", Trace: "current", Sources: []string{"other/p"}},
	}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	if len(g.Calls) != 1 || !slices.Equal(g.Calls["current/c"].Sources, []string{"n/a"}) {
		t.Fatal(g.Calls)
	}
}

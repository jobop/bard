package server

import (
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestLinkedDeliveries(t *testing.T) {
	rows := []api.Observation{
		{Session: "a/owner", Harness: "pi", Kind: "open", Trace: "a", Span: "root"},
		{Session: "a/owner", Harness: "pi", Kind: "publish", Trace: "a", Span: "first", Parent: "root"},
		{Session: "a/owner", Harness: "pi", Kind: "publish", Trace: "a", Span: "second", Parent: "root"},
		{Session: "x/other", Harness: "pi", Kind: "publish", Trace: "a", Span: "bad", Parent: "root"},
		{Session: "b/worker", Harness: "dsh", Kind: "open", Trace: "a", Span: "read", Sources: []string{"a/first", "a/second", "a/bad", "a/root", "absent/id"}},
		{Session: "b/worker", Harness: "dsh", Kind: "open", Trace: "c", Span: "next", Sources: []string{"a/first", "a/bad"}},
	}
	slices.Reverse(rows)
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	call := g.Calls["a/read"]
	if len(g.Calls) != 1 || call.Caller != "" || !slices.Equal(call.Sources, []string{"a/owner"}) || g.Sessions["a/owner"].Readable {
		t.Fatal(g)
	}
	// A mismatched duplicate publication invalidates the reference.
	rows = append(rows, api.Observation{Session: "x/other", Harness: "pi", Kind: "publish", Trace: "a", Span: "first", Parent: "root"})
	rows[1].Sources = []string{"a/first"}
	g = api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	if len(g.Calls) != 0 {
		t.Fatal(g)
	}
}

func TestAmbiguousReentry(t *testing.T) {
	rows := []api.Observation{
		{Session: "a/lead", Harness: "pi", Trace: "t", Span: "a", Kind: "open"},
		{Session: "a/lead", Harness: "pi", Trace: "t", Span: "d", Parent: "a", Kind: "dispatch"},
		{Session: "b/work", Harness: "pi", Trace: "t", Span: "b", Parent: "d", Kind: "open"},
	}
	count := func() int { g := api.Graph{Sessions: map[string]api.Meta{}}; discover(&g, rows); return len(g.Calls) }
	rows = append(rows, rows[2])
	if count() != 1 {
		t.Fatal("identical archive copy broke discovery")
	}
	rows[3].Span = "b-again"
	if count() != 0 {
		t.Fatal("merged different activations under one dispatch")
	}
}

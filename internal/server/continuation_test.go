package server

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func continuationRows() []api.Observation {
	rows := []api.Observation{
		{Kind: "open", Session: "n/controller", Span: "root"},
		{Kind: "dispatch", Session: "n/controller", Span: "first", Parent: "root", Sequence: 1},
		{Kind: "open", Session: "a/design", Span: "a1", Parent: "first"},
		{Kind: "receive", Session: "n/controller", Span: "ra", Parent: "first", Sequence: 2},
		{Kind: "dispatch", Session: "n/controller", Span: "dev", Parent: "root", Sequence: 3},
		{Kind: "open", Session: "b/code", Span: "b1", Parent: "dev"},
		{Kind: "receive", Session: "n/controller", Span: "rb", Parent: "dev", Sequence: 4},
		{Kind: "dispatch", Session: "n/controller", Span: "final", Parent: "root", Sequence: 5},
		{Kind: "open", Session: "c/verdict", Span: "c1", Parent: "final"},
		{Kind: "receive", Session: "n/controller", Span: "rc", Parent: "final", Sequence: 6},
		{Kind: "open", Session: "n/controller", Trace: "new", Span: "root"},
		{Kind: "dispatch", Session: "n/controller", Trace: "new", Span: "ask", Parent: "root", Sequence: 1, Resume: "old/rb", After: "old/rc"},
		{Kind: "open", Session: "b/code", Trace: "new", Span: "b2", Parent: "ask"},
	}
	for i := range rows {
		if rows[i].Trace == "" {
			rows[i].Trace = "old"
		}
		rows[i].Harness = "pi"
		rows[i].RecordedAt = 100
	}
	return rows
}

func TestResumeReceipts(t *testing.T) {
	rng := rand.New(rand.NewSource(32))
	for _, tt := range []struct {
		name          string
		change        func([]api.Observation)
		resume, after bool
	}{
		{"explicit delivery", func(r []api.Observation) {}, true, true},
		{"previous history only", func(r []api.Observation) { r[11].After = "" }, true, false},
		{"same ID alone", func(r []api.Observation) { r[11].Resume = ""; r[11].After = "" }, false, false},
		{"wrong session", func(r []api.Observation) { r[12].Session = "b/other" }, false, false},
		{"wrong controller", func(r []api.Observation) { r[10].Session = "z/controller"; r[11].Session = r[10].Session }, false, false},
		{"missing result", func(r []api.Observation) { r[9].Kind = "open" }, false, false},
		{"unconfirmed resume", func(r []api.Observation) { r[11].Resume = "old/dev" }, false, false},
		{"different activation", func(r []api.Observation) { r[11].Resume = "old/ra" }, false, false},
		{"earlier receipt", func(r []api.Observation) { r[11].After = "old/ra" }, false, false},
		{"disabled", func(r []api.Observation) { r[12].UpstreamDisabled = true }, false, false},
		{"previous disabled", func(r []api.Observation) { r[5].UpstreamDisabled = true }, false, false},
		{"expired", func(r []api.Observation) { r[11].RecordedAt = 200 }, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows := continuationRows()
			tt.change(rows)
			rows = append(rows, rows...)
			for range 12 {
				rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
				g := api.Graph{Sessions: map[string]api.Meta{}}
				joinCalls(&g, rows, 100)
				c, ok := g.Calls["new/ask"]
				if !ok || (c.Resume == "old/dev") != tt.resume || (len(c.Sources) > 0) != tt.after || tt.after && !slices.Equal(c.Sources, []string{"c/verdict"}) {
					t.Fatal(c)
				}
				var keys []string
				g.WalkUpstream([]string{"new/ask"}, nil, func(k string, _ api.Invocation, _ int) { keys = append(keys, k) })
				if slices.Contains(keys, "old/dev") != tt.resume || slices.Contains(keys, "old/final") {
					t.Fatal(keys)
				}
				if slices.Contains(g.Calls["old/dev"].Prior, "c/verdict") {
					t.Fatal("future result changed an earlier call")
				}
			}
		})
	}
}

func TestPublishedSessionContinuation(t *testing.T) {
	rows := continuationRows()[:7]
	rows = append(rows, api.Observation{Kind: "publish", Session: "b/code", Harness: "pi", Trace: "old", Span: "p", Parent: "b1"},
		api.Observation{Kind: "open", Session: "b/code", Harness: "pi", Trace: "old", Span: "b2", Sources: []string{"old/p"}})
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	c := g.Calls["old/b2"]
	if c.Resume != "old/dev" || !slices.Equal(c.ParentCalls, []string{"old/dev"}) || len(c.Sources) != 0 {
		t.Fatal(c)
	}
}

// Neither ordering of a pair of mutually linked dispatches is safe.
func TestCrossTraceResumeCycle(t *testing.T) {
	rows := continuationRows()
	rows[4].Resume = "new/r"
	rows[11].After = ""
	rows = append(rows, api.Observation{Trace: "new", Session: "n/controller", Kind: "receive", Span: "r", Parent: "ask", Harness: "pi", Sequence: 2})
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	for _, key := range []string{"old/dev", "new/ask"} {
		if _, ok := g.Calls[key]; ok {
			t.Fatalf("retained cyclic %s", key)
		}
	}
	if _, ok := g.Calls["old/first"]; !ok {
		t.Fatal("lost unrelated work")
	}
}

func TestAmbiguousSelfPublications(t *testing.T) {
	rows := []api.Observation{
		{Kind: "open", Span: "one"},
		{Kind: "publish", Span: "p1", Parent: "one"},
		{Kind: "open", Span: "two"},
		{Kind: "publish", Span: "p2", Parent: "two"},
		{Kind: "open", Span: "next", Sources: []string{"t/p1", "t/p2"}},
	}
	for i := range rows {
		rows[i].Session = "n/s"
		rows[i].Trace = "t"
		rows[i].Harness = "pi"
	}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&g, rows)
	if len(g.Calls) != 0 {
		t.Fatal("ambiguous cursor selected", g.Calls)
	}
}

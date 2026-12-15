package server

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

// Simulate a caller's local event stream. The oracle only knows what has
// arrived when it dispatches; the registry receives shuffled, duplicated spans.
func TestCausalScheduleMatrix(t *testing.T) {
	const ttl int64 = 13
	for seed := int64(0); seed < 512; seed++ {
		rng := rand.New(rand.NewSource(seed))
		type task struct {
			id, span string
			at       int64
		}
		var rows []api.Observation
		expected := map[string][]string{}
		for epoch := 0; epoch < 2; epoch++ {
			root := fmt.Sprintf("root%d", epoch)
			rows = append(rows, api.Observation{Kind: "open", Session: "a/root", Span: root, RecordedAt: 100})
			var pending, done []task
			for i := int64(1); i <= 32; i++ {
				now := 100 + i
				span := fmt.Sprintf("%s-%d", root, i)
				if len(pending) > 0 && rng.Intn(100) < 45 {
					j := rng.Intn(len(pending))
					item := pending[j]
					pending = slices.Delete(pending, j, j+1)

					done = append(done, item)
					rows = append(rows, api.Observation{Session: "a/root", Kind: "receive", Span: span, Parent: item.span, Sequence: i, RecordedAt: now})
					continue
				}
				id := fmt.Sprintf("b/worker%d", rng.Intn(6))
				pending = append(pending, task{id: id, span: span, at: now})
				rows = append(rows, api.Observation{Session: "a/root", Kind: "dispatch", Span: span, Parent: root, Sequence: i, RecordedAt: now},
					api.Observation{Session: id, Kind: "open", Span: "child" + span, Parent: span, RecordedAt: now + int64(rng.Intn(20))})
				var want []string
				for k := len(done) - 1; k >= 0; k-- {
					prev := done[k]
					if prev.at+ttl > now && prev.id != id && !slices.Contains(want, prev.id) {
						want = append(want, prev.id)
					}
				}
				expected["trace/"+span] = want
			}
		}
		for i := range rows {
			rows[i].Trace = "trace"
			rows[i].Harness = "pi"
		}
		for n := len(rows); n > 0; n-- {
			if rng.Intn(3) == 0 {
				replay := rows[n-1]
				replay.RecordedAt += 300
				rows = append(rows, replay)
			}
		}
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		g := api.Graph{Sessions: map[string]api.Meta{}}
		joinCalls(&g, rows, ttl)
		if len(g.Calls) != len(expected) {
			t.Fatalf("seed %d: %d calls, want %d", seed, len(g.Calls), len(expected))
		}
		for k, want := range expected {
			got, ok := g.Calls[k]
			if !ok || !slices.Equal(got.Prior, want) {
				t.Fatalf("seed=%d key=%s got %v want %v", seed, k, got.Prior, want)
			}
		}
	}
}

func completedCall() []api.Observation {
	rows := []api.Observation{
		{Kind: "open", Session: "a/root", Span: "root", RecordedAt: 10},
		{Kind: "dispatch", Session: "a/root", Span: "one", Parent: "root", Sequence: 1, RecordedAt: 11},
		{Kind: "open", Session: "b/worker", Span: "child", Parent: "one", RecordedAt: 12},
		{Kind: "receive", Session: "a/root", Span: "end", Parent: "one", Sequence: 2, RecordedAt: 13},
	}
	for i := range rows {
		rows[i].Trace = "t"
		rows[i].Harness = "pi"
	}
	return rows
}
func TestArchiveKeepsTerminalReceipt(t *testing.T) {
	for _, id := range []string{"a/root", "b/worker"} {
		rows := completedCall()
		g := api.Graph{Sessions: map[string]api.Meta{}}
		joinCalls(&g, related(id, rows), 5)
		if len(related(id, rows)) != 4 || g.Calls["t/one"].ExpiresAt != 16 {
			t.Errorf("archive %s lost dispatch deadline: %+v", id, g.Calls)
		}
		if view, _ := g.Active(16); len(view.Calls) != 0 {
			t.Errorf("expired call resurrected for %s", id)
		}
	}
}
func TestReceiptCannotCrossHarnessOrCounterMode(t *testing.T) {
	for _, scenario := range []string{"foreign receipt", "foreign dispatch", "missing counter", "reused sequence"} {
		t.Run(scenario, func(t *testing.T) {
			rows := append(completedCall(), api.Observation{Trace: "t", Harness: "pi", Kind: "dispatch", Session: "a/root", Span: "two", Parent: "root", Sequence: 3, RecordedAt: 14}, api.Observation{Trace: "t", Harness: "pi", Kind: "open", Session: "c/next", Span: "c", Parent: "two", RecordedAt: 15})
			switch scenario {
			case "foreign receipt":
				rows[3].Harness = "dsh"
			case "foreign dispatch":
				rows[1].Harness = "dsh"
			case "missing counter":
				rows[3].Sequence = 0
			case "reused sequence":
				rows[3].Sequence = 1
			}
			g := api.Graph{Sessions: map[string]api.Meta{}}
			joinCalls(&g, rows, 5)
			if len(g.Calls["t/two"].Prior) > 0 {
				t.Errorf("bad prior %+v", g.Calls)
			}
			if c, ok := g.Calls["t/one"]; ok && c.ExpiresAt != 16 {
				t.Errorf("invalid completion %+v", c)
			}
		})
	}
}

func TestLinkedRootActivityNeverExtendsLease(t *testing.T) {
	rows := []api.Observation{
		{Trace: "t", Kind: "open", Span: "p", Session: "a/pub", Harness: "pi", RecordedAt: 4},
		{Trace: "t", Kind: "publish", Span: "send", Parent: "p", Session: "a/pub", Harness: "pi", RecordedAt: 5},
		{Trace: "u", Kind: "open", Span: "r", Session: "b/react", Harness: "pi", Sources: []string{"t/send"}, RecordedAt: 8},
		{Trace: "u", Kind: "dispatch", Span: "d", Parent: "r", Session: "b/react", Harness: "pi", Sequence: 1, RecordedAt: 14},
		{Trace: "u", Kind: "open", Span: "c", Parent: "d", Session: "c/work", Harness: "pi", RecordedAt: 15},
		{Trace: "u", Kind: "receive", Span: "ack", Parent: "d", Session: "b/react", Harness: "pi", Sequence: 2, RecordedAt: 16},
	}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	joinCalls(&g, rows, 5)
	if g.Calls["u/r"].ExpiresAt != 13 || g.Calls["u/d"].ExpiresAt != 19 {
		t.Fatal(g.Calls)
	}
}

func BenchmarkReplayedTopology(b *testing.B) {
	var rows []api.Observation
	for i := 0; i < 32; i++ {
		for _, row := range completedCall() {
			row.Trace = fmt.Sprint(i)
			for range 32 {
				rows = append(rows, row)
			}
		}
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		g := api.Graph{Sessions: map[string]api.Meta{}}
		joinCalls(&g, rows, 10)
		if len(g.Calls) != 32 {
			b.Fatal(len(g.Calls))
		}
	}
}

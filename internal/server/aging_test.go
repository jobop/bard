package server

import (
	"slices"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestAgingKeepsLiveDependenciesButNotNewOnes(t *testing.T) {
	rows := []api.Observation{
		{Session: "a/root", Kind: "open", Span: "root", RecordedAt: 90},
		{Session: "a/root", Kind: "dispatch", Span: "one", Parent: "root", Sequence: 1, RecordedAt: 94},
		{Session: "b/worker", Kind: "open", Span: "child", Parent: "one", RecordedAt: 95},
		{Session: "a/root", Kind: "receive", Span: "r", Parent: "one", Sequence: 2, RecordedAt: 100},
		{Session: "a/root", Kind: "dispatch", Span: "two", Parent: "root", Sequence: 3, RecordedAt: 102},
		{Session: "c/next", Kind: "open", Span: "next", Parent: "two", RecordedAt: 103},
		{Session: "a/root", Kind: "dispatch", Span: "three", Parent: "root", Sequence: 4, RecordedAt: 120},
		{Session: "d/later", Kind: "open", Span: "later", Parent: "three", RecordedAt: 125},
	}
	retry := rows[3]
	retry.RecordedAt = 115
	rows = append(rows, retry)
	for i := range rows {
		rows[i].Trace = "t"
		rows[i].Harness = "pi"
	}
	slices.Reverse(rows)
	g := api.Graph{Version: "v1", Sessions: map[string]api.Meta{}}
	joinCalls(&g, rows, 10)
	live, next := g.Active(103)
	if len(live.Calls) != 3 || next != 104 || live.Version != "v1" {
		t.Fatal(live, next)
	}
	after, next := g.Active(104)
	if len(after.Calls) != 2 || next != 105 || after.Version == live.Version || len(g.Calls) != 3 {
		t.Fatal(after, next)
	}
	if !slices.Equal(after.Calls["t/two"].Prior, []string{"b/worker"}) || len(after.Calls["t/three"].Prior) > 0 {
		t.Fatal(after.Calls)
	}
	if all, _ := g.Active(180); len(all.Calls) != 0 || len(all.Sessions) != 0 {
		t.Fatal("expired sessions or calls remained")
	}
	historical := api.Graph{Sessions: map[string]api.Meta{}}
	discover(&historical, rows)
	if len(historical.Calls) != 3 {
		t.Fatal("lost archive evidence")
	}
}

func TestExpiryInvalidatesConditionalRead(t *testing.T) {
	w := ageWindow{base: "base", version: "v", next: 100}
	if w.valid("different", 99) || !w.valid("base", 99) || w.valid("base", 100) {
		t.Fatal("expiry must invalidate unchanged revision")
	}
	if _, err := New(api.Config{CallIdleSeconds: -1}); err == nil {
		t.Fatal("negative retention")
	}
}

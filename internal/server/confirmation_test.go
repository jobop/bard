package server

import (
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestConfirmationNeedsArchivedEdges(t *testing.T) {
	const tr = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const key = tr + "/2222222222222222"
	const session = "b/last"
	events := []api.Observation{
		{Session: "a/parent", Kind: "open", Span: "1111111111111111"},
		{Session: "a/parent", Kind: "dispatch", Span: "2222222222222222", Parent: "1111111111111111", Sequence: 3},
		{Session: session, Kind: "open", Span: "3333333333333333", Parent: "2222222222222222"},
		{Session: "a/parent", Kind: "dispatch", Span: "4444444444444444", Parent: "1111111111111111", Sequence: 1},
		{Session: "a/first", Kind: "open", Span: "5555555555555555", Parent: "4444444444444444"},
		{Session: "a/parent", Kind: "receive", Span: "6666666666666666", Parent: "4444444444444444", Sequence: 2},
	}
	for i := range events {
		events[i].Trace = tr
		events[i].Harness = "pi"
	}
	s := Registry{cfg: api.Config{Nodes: map[string]string{"a": "demo", "b": "demo"}, Archives: map[string]string{"demo": "archive:1"}},
		saved: map[string]archived{}, nodes: map[string]lease{"demo/a": {Registration: api.Registration{Observations: events}}}}
	m := api.Meta{Version: api.Digest([]byte("snapshot")), Address: "archive:1", Harness: "pi"}
	q := api.ArchiveCheck{Session: session, Version: m.Version, Calls: map[string]api.Invocation{key: {Caller: "a/parent", Callee: session, Prior: []string{"a/first"}}}}
	for i := 0; i <= len(events); i++ {
		s.saved["demo/"+session] = archived{Meta: m, Evidence: events[:i]}
		if s.recoverable("b", "demo", q) != (i == len(events)) {
			t.Fatalf("unexpected confirmation with %d archived events", i)
		}
	}
	q.Version = api.Digest([]byte("new"))
	if s.recoverable("b", "demo", q) {
		t.Fatal("confirmed a stale archive")
	}
	q.Version = m.Version
	q.Calls[key] = api.Invocation{Callee: session, Sources: []string{"a/first"}}
	if s.recoverable("b", "demo", q) {
		t.Fatal("substituted a prior result for a delivered source")
	}
}

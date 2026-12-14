package server

import (
	"encoding/json"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestArchiveEvidenceScope(t *testing.T) {
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := api.Observation{Trace: trace, Span: "1111111111111111", Kind: "open", Session: "a/x", Harness: "pi"}
	shell := api.Observation{Trace: trace, Span: "2222222222222222", Parent: root.Span, Kind: "dispatch", Session: "a/x", Harness: "pi"}
	child := api.Observation{Trace: trace, Span: "3333333333333333", Parent: shell.Span, Kind: "open", Session: "b/y", Harness: "dsh"}
	s := Registry{cfg: api.Config{Nodes: map[string]string{"a": "one", "b": "two"}}, nodes: map[string]lease{"b": {Registration: api.Registration{Observations: []api.Observation{child}}}}}
	p := api.Publication{Session: "a/x", Meta: api.Meta{Harness: "pi"}, Evidence: []api.Observation{root, shell}}
	record, ok := s.retain(p, "a", "one")
	if !ok || len(record.Evidence) != 1 || record.Evidence[0].Span != root.Span {
		t.Fatal(record)
	}
	s.cfg.Nodes["b"] = "one"
	record, ok = s.retain(p, "a", "one")
	if !ok || len(record.Evidence) != 3 {
		t.Fatal(record)
	}
	delete(s.cfg.Nodes, "b")
	var restored []api.Observation
	s.restore("one", record, &restored)
	if len(restored) != 2 {
		t.Fatal(restored)
	}
	p.Evidence = append(p.Evidence, child)
	if _, ok = s.retain(p, "a", "one"); ok {
		t.Fatal("accepted another node's evidence")
	}
	p.Evidence[2] = shell
	p.Evidence[2].Trace = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, ok = s.retain(p, "a", "one"); ok {
		t.Fatal("accepted an unrelated trace")
	}
}

func TestLegacyArchiveMetadata(t *testing.T) {
	var a archived
	if err := json.Unmarshal([]byte(`{"version":"abc","harness":"pi"}`), &a); err != nil || a.Meta.Version != "abc" || len(a.Evidence) != 0 {
		t.Fatal(a, err)
	}
}

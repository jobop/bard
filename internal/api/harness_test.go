package api

import (
	"encoding/json"
	"testing"
)

func TestHarnessAliases(t *testing.T) {
	for _, raw := range []string{`{"provider":"pi"}`, `{"harness":"pi"}`, `{"provider":"pi","harness":"pi"}`} {
		var m Meta
		var s Spec
		if json.Unmarshal([]byte(raw), &m) != nil || json.Unmarshal([]byte(raw), &s) != nil || s.Provider != "pi" || s.Harness != "pi" || m.Provider != "pi" || m.Harness != "pi" {
			t.Fatal(raw, s, m)
		}
	}
	for _, raw := range []string{`{"provider":"pi","harness":"dsh"}`, `{"harness":"unknown"}`, `{}`} {
		if json.Unmarshal([]byte(raw), new(Meta)) == nil || json.Unmarshal([]byte(raw), new(Spec)) == nil {
			t.Fatal("accepted", raw)
		}
	}
	if json.Unmarshal([]byte(`{"harness":"pi","extra":1}`), new(Meta)) == nil {
		t.Fatal("unknown metadata accepted")
	}
}

func TestScriptObservationsWithoutSessionProvider(t *testing.T) {
	event := Observation{
		Session: "a/launcher", Kind: "open", Harness: ScriptHarness,
		Trace: "0123456789abcdef0123456789abcdef", Span: "1111111111111111",
	}
	if !event.Valid("a") || event.Valid("b") {
		t.Fatal("invalid script identity handling")
	}
	event.Harness = "unknown"
	if event.Valid("a") {
		t.Fatal("accepted unknown emitter")
	}
	entry := Meta{Provider: ScriptHarness, Harness: ScriptHarness, Retrieval: "observed"}
	b, err := json.Marshal(entry)
	if err != nil || json.Unmarshal(b, new(Meta)) != nil {
		t.Fatal("unreadable script placeholder did not round-trip")
	}
	spec := Spec{Harness: ScriptHarness}
	if spec.Normalize() == nil {
		t.Fatal("script selected as a session provider")
	}
	entry.Version, entry.Count = Digest([]byte("body")), 1
	if entry.Valid() {
		t.Fatal("script session registration accepted")
	}
	for _, raw := range []string{
		`{"harness":"script","provider":"script","retrieval":"observed","readable":true}`,
		`{"harness":"script","provider":"script","retrieval":"daemon"}`,
		`{"harness":"script","provider":"script","retrieval":"observed","size":12}`,
		`{"harness":"script","provider":"pi","retrieval":"observed"}`,
	} {
		if json.Unmarshal([]byte(raw), new(Meta)) == nil {
			t.Fatal("accepted", raw)
		}
	}
}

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

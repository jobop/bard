package extension

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestReportPolicy(t *testing.T) {
	var c api.Config
	if err := json.Unmarshal([]byte(`{"metadata":{"project":"global","team":"SRE"},"sessions":{"a":{"harness":"pi","metadata":{"project":"A"}}},"reportPlugins":[{"name":"set","options":{"match":{"project":"A"},"values":{"role":"research"}}}]}`), &c); err != nil {
		t.Fatal(err)
	}
	chain, err := NewReports(c)
	if err != nil {
		t.Fatal(err)
	}
	raw := api.Meta{Harness: "pi", Version: "same", Metadata: c.Sessions["a"].Metadata}
	m, err := chain.Apply("n/a", raw)
	if err != nil || m.Metadata["team"] != "SRE" || m.Metadata["project"] != "A" || m.Metadata["role"] != "research" || len(raw.Metadata) != 1 || m.Version != "same" {
		t.Fatal(m, err)
	}
	for _, bad := range []string{`{"a":null}`, `{"a":[]}`, `{"a":"\n"}`, `{"bad key":"x"}`, `{"a":"` + strings.Repeat("x", 257) + `"}`} {
		var m api.Metadata
		if json.Unmarshal([]byte(bad), &m) == nil {
			t.Fatalf("invalid metadata accepted: %s", bad)
		}
	}
	oversize := api.Metadata{}
	for i := 0; i < 8; i++ {
		oversize[string(rune('a'+i))] = strings.Repeat("a", 256)
	}
	if oversize.Valid() {
		t.Fatal("JSON envelope exceeded metadata budget")
	}
	for _, opt := range []string{`{"mode":"include"}`, `{"mode":"invalid","harness":"pi"}`, `{"mode":"exclude","harness":"pi","typo":true}`} {
		if _, err := NewChain("server", []api.Plugin{{Name: "filter", Options: json.RawMessage(opt)}}); err == nil {
			t.Fatal(opt)
		}
	}
	if _, err := NewChain("server", []api.Plugin{{Name: "unknown"}}); err == nil {
		t.Fatal("unknown filter accepted")
	}
}

func TestIsolatedGraph(t *testing.T) {
	g := api.Graph{Sessions: map[string]api.Meta{"a/s": {Readable: true, Metadata: api.Metadata{"team": "red"}}, "b/t": {Readable: true, Address: "safe"}, "c/t": {}},
		Calls: map[string]api.Invocation{"call": {Callee: "b/t", Caller: "a/s", Prior: []string{"a/s"}, Sources: []string{"c/t"}}}}
	specs := []api.Plugin{
		{Name: "filter", Options: json.RawMessage(`{"node":"b","mode":"exclude","match":{"team":"red"}}`)},
		{Name: "filter", Options: json.RawMessage(`{"node":"b","mode":"exclude","readable":false}`)},
		{Name: "set", Options: json.RawMessage(`{"node":"b","values":{"color":"blue"}}`)},
	}
	chain, err := NewChain("server", specs)
	if err != nil {
		t.Fatal(err)
	}
	out, err := chain.Apply("b", "demo", g)
	call, ok := out.Calls["call"]
	if err != nil || !ok || call.Caller != "" || len(call.Prior)+len(call.Sources) != 0 || len(out.Sessions) != 1 || out.Sessions["b/t"].Address != "safe" || out.Sessions["b/t"].Metadata["color"] != "blue" {
		t.Fatal(out, err)
	}
	other, err := chain.Apply("a", "demo", g)
	if err != nil || len(other.Sessions) != 3 || other.Sessions["b/t"].Metadata["color"] != "" || len(other.Calls["call"].Prior) != 1 {
		t.Fatal("cross-reader mutation", other, err)
	}
	if chain.Version("a", "demo", "1") == chain.Version("b", "demo", "1") {
		t.Fatal("view revision is not scoped")
	}
	for _, bad := range []Processor{
		func(_ Context, v *View) error { v.Sessions["c/t"] = Session{Readable: true}; return nil },
		func(_ Context, v *View) error { v.Sessions["c/t"].Metadata["hidden"] = "x"; return nil },
		func(_ Context, v *View) error { v.Sessions["unknown"] = Session{}; return nil },
		func(_ Context, v *View) error { v.Calls["call"].Prior[0] = "c/t"; return nil },
		func(_ Context, v *View) error { panic("failure") },
	} {
		chain.steps = []step[Processor]{{"bad", bad}}
		if _, err := chain.Apply("b", "demo", g); err == nil || g.Calls["call"].Prior[0] != "a/s" {
			t.Fatal("unsafe edit")
		}
	}
}

func TestTopologyFilterCannotChangeReadPolicy(t *testing.T) {
	g := api.Graph{Sessions: map[string]api.Meta{"b/y": {}}, Calls: map[string]api.Invocation{
		"call": {Callee: "b/y", UpstreamDisabled: true},
	}}
	v := project(g)
	v.Calls["call"] = api.Invocation{Callee: "b/y"}
	if _, err := v.apply(g); err == nil {
		t.Fatal("accepted a policy change")
	}
}

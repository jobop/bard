package harness

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestsHaveAdapters(t *testing.T) {
	files, err := manifests.ReadDir(".")
	if err != nil || len(files) != len(Names()) {
		t.Fatalf("manifests %v, adapters %v, error %v", files, Names(), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(file.Name(), ".json")
		if _, ok := Lookup(name); !ok {
			t.Fatalf("missing adapter for %s", file.Name())
		}
	}
}

func TestRejectConflictingIntegrations(t *testing.T) {
	base, _ := Lookup("pi")
	base.Name, base.Flag = "fixture", "fixture-dir"
	if err := validate(base); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Adapter){
		func(a *Adapter) { a.Name = "pi" },
		func(a *Adapter) { a.Flag = "pi-dir" },
		func(a *Adapter) { a.Skill = a.Plugin },
		func(a *Adapter) { a.Plugin = "../escape.js" },
		func(a *Adapter) { a.Source.Path = "/outside" },
		func(a *Adapter) { a.Store = nil },
		func(a *Adapter) { a.Store = DirectoryStore{} },
		func(a *Adapter) { a.Store = DatabaseStore{} },
		func(a *Adapter) { a.Native = nil },
	} {
		a := base
		edit(&a)
		if validate(a) == nil {
			t.Errorf("invalid manifest accepted: %+v", a.Manifest)
		}
	}
}

func TestLocationAndCustomProbe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FIXTURE_HOME", "relative")
	a := Adapter{Manifest: Manifest{Config: Location{Env: "FIXTURE_HOME", Base: ".agent", Path: "config"}}}
	a.Probe = func(root string) bool { return root == filepath.Join(home, ".agent/config") }
	if !a.Detected(home) {
		t.Fatal("relative override escaped the default root")
	}
	t.Setenv("FIXTURE_HOME", filepath.Join(home, "other"))
	if a.Detected(home) {
		t.Fatal("custom probe ignored an absolute location")
	}
}

func TestCarrierUsesOneHop(t *testing.T) {
	t.Setenv("BARD_TRACEPARENT", "parent")
	t.Setenv("BARD_INVOCATION", "old")
	t.Setenv("DSH_BARD_TRACEPARENT", "child")
	t.Setenv("DSH_BARD_INVOCATION", "")
	if parent, id := Carrier(); parent != "child" || id != "" {
		t.Fatal(parent, id)
	}
	t.Setenv("DSH_BARD_TRACEPARENT", "")
	if parent, id := Carrier(); parent != "parent" || id != "old" {
		t.Fatal(parent, id)
	}
}

func TestBaggageFollowsSelectedCarrier(t *testing.T) {
	t.Setenv("BARD_BAGGAGE", "bard.load_upstream=false")
	t.Setenv("BARD_TRACEPARENT", "outer")
	t.Setenv("DSH_BARD_TRACEPARENT", "inner")
	t.Setenv("DSH_BARD_INVOCATION", "")
	t.Setenv("DSH_BARD_BAGGAGE", "")
	if parent, _, bag := CallContext(); parent != "inner" || bag != "" {
		t.Fatal(parent, bag)
	}
	t.Setenv("DSH_BARD_BAGGAGE", "bard.load_upstream=true")
	t.Setenv("DSH_BARD_TRACEPARENT", "")
	if parent, _, bag := CallContext(); parent != "outer" || bag != "bard.load_upstream=false" {
		t.Fatal(parent, bag)
	}
}

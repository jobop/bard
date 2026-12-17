package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

func TestRuntimeJSONL(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "order.jsonl")
	src := api.Source{Path: dir, JSONL: &harness.JSONL{IDField: "sid", RoleField: "who", TextField: "body"}}
	if err := ValidateSources(api.Config{AutoPublish: map[string]api.Source{"x-orders": src}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := src.Adapter("pi"); ok {
		t.Fatal("runtime override of built-in")
	}
	if _, ok := harness.Lookup("x-orders"); ok {
		t.Fatal("adapter leaked across configurations")
	}
	for _, data := range []string{
		`{"sid":"wrong","who":"user","body":"wrong"}`,
		"{\"sid\":\"order\"}\n{\"sid\":\"other\",\"who\":\"assistant\",\"body\":\"mixed\"}",
		`{"sid":"order","who":"tool","body":"hidden"}`,
	} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Automatic("x-orders", "order", file, src); err == nil {
			t.Fatal("accepted mismatched or hidden record", data)
		}
	}
	if err := os.WriteFile(file, []byte(`{"sid":"order","who":"user","body":"yes","secret":"nope"}`), 0600); err != nil {
		t.Fatal(err)
	}
	data, _, err := Automatic("x-orders", "order", file, src)
	if err != nil || !strings.Contains(string(data), "yes") || strings.Contains(string(data), "nope") {
		t.Fatal(string(data), err)
	}
	src.Mode = "native"
	if _, _, err := Automatic("x-orders", "order", file, src); err == nil {
		t.Fatal("unexpected raw export")
	}
}

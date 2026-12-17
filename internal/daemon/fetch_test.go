package daemon

import (
	"github.com/jobop/bard/internal/api"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestAtomicCache(t *testing.T) {
	d := &Daemon{}
	path := t.TempDir() + "/test.json"
	m := api.Meta{Version: api.Digest([]byte("good")), Size: 4}
	if _, e := d.saveCache(path, m, strings.NewReader("good")); e != nil {
		t.Fatal(e)
	}
	if _, e := d.saveCache(path, m, strings.NewReader("evil")); e == nil {
		t.Fatal("accepted wrong digest")
	}
	if _, ok := validCache(path, m); !ok {
		t.Fatal("lost valid cache")
	}
	if runtime.GOOS == "windows" {
		return
	} // ACL rejection is tested separately on Windows.
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, ok := validCache(path, m); ok {
		t.Fatal("unsafe permissions")
	}
}

func TestPinnedPathSurvivesNewDelivery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{}
	d.lib.cfg = api.Config{Node: "a", Namespace: "t", CacheDir: dir}
	const id = "a/source"
	publish := func(text string) string {
		data := []byte(text)
		v := api.Digest(data)
		d.lib.items = map[string]*snapshot{id: {meta: api.Meta{Version: v, Count: 1, Provider: "pi", Harness: "pi", Size: len(data)}, data: data}}
		return v
	}
	fetch := func(v string) File {
		f, err := d.fetch(api.Query{Session: id, Version: v})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	h1 := publish("first")
	first := fetch(h1)
	if !fetch(h1).Cached {
		t.Fatal("same delivery downloaded twice")
	}
	h2 := publish("second")
	if _, err := d.fetch(api.Query{Session: id, Version: h1}); err == nil {
		t.Fatal("substituted current data for absent historical snapshot")
	}
	second := fetch(h2)
	latest := fetch("")
	if first.Path == second.Path || first.Path == latest.Path || second.Path == latest.Path {
		t.Fatal("pinned and mutable paths aliased")
	}
	if data, err := os.ReadFile(first.Path); err != nil || string(data) != "first" {
		t.Fatal("original evidence changed", err)
	}
}

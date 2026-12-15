package server

import (
	"github.com/jobop/bard/internal/api"
	"testing"
)

func TestClusterTransport(t *testing.T) {
	for _, ep := range []string{"host", "host:0", "file:///etc", ""} {
		if _, e := clientConfig(api.MySQL{Cluster: "a", Address: ep, Database: "bard", User: "bard"}); e == nil {
			t.Fatal("invalid endpoint accepted", ep)
		}
	}
}
func TestRevisionAcrossReplicas(t *testing.T) {
	build := func() *Registry {
		r, _ := New(api.Config{Nodes: map[string]string{"a": "t", "b": "t"}})
		r.shared = &cluster{mods: map[string]map[string]int64{}, versions: map[string]string{}}
		return r
	}
	a, b := build(), build()
	put := func(r *Registry, k string, v int64) {
		if e := r.apply("nodes/t/"+k, []byte("{}"), v, false); e != nil {
			t.Fatal(e)
		}
	}
	put(a, "a", 8)
	put(a, "b", 10)
	put(b, "b", 10)
	put(b, "a", 8)
	before := a.shared.version("t")
	if before != b.shared.version("t") {
		t.Fatal("order changed version")
	}
	if e := a.apply("nodes/t/a", nil, 11, true); e != nil {
		t.Fatal(e)
	}
	fresh := build()
	put(fresh, "b", 10)
	if a.shared.version("t") == before || a.shared.version("t") != fresh.shared.version("t") {
		t.Fatal("deletion and fresh snapshot disagree")
	}
}

func TestCompactionCursorBoundary(t *testing.T) {
	c := cluster{cursor: 12, tombstoneRevisions: 4}
	for head, want := range map[int64]bool{10: true, 12: false, 13: false, 16: false, 17: true, 10000: true} {
		if c.needsFullSync(head) != want {
			t.Fatalf("head %d: expected full=%v", head, want)
		}
	}
	c.tombstoneRevisions = 0
	if c.needsFullSync(10000) {
		t.Fatal("unbounded log forced full sync")
	}
	if _, err := clientConfig(api.MySQL{Cluster: "test", Database: "db", User: "bard", Socket: "/tmp/test", TombstoneRevisions: -1}); err == nil {
		t.Fatal("negative compaction horizon")
	}
}

package server

import (
	"github.com/jobop/bard/internal/api"
	"testing"
)

func TestClusterTransport(t *testing.T) {
	for _, ep := range []string{"http://example.org:2379", "https://example.org:2379", "file:///etc", ""} {
		if _, e := clientConfig(api.Etcd{Cluster: "a", Endpoints: []string{ep}}); e == nil {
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

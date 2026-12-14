package daemon

import (
	"github.com/jobop/bard/internal/api"
	"testing"
	"time"
)

func TestUpstreamCache(t *testing.T) {
	d := &Daemon{interval: time.Second, fetched: time.Now().Add(-time.Minute)}
	d.graph = api.Graph{Version: "1", Edges: [][3]string{{"a/x", "delegates", "b/y"}, {"b/y", "depends_on", "c/z"}, {"b/y", "hands_off", "d/w"}}, Sessions: map[string]api.Meta{"b/y": {}}}
	d.lib.cfg.Node = "b"
	for range 100 {
		result, e := d.dispatch(api.Query{Op: "upstream", Current: "b/y"})
		if e != nil {
			t.Fatal(e)
		}
		g := result.(api.Graph)
		if !g.Stale || len(g.Sessions) != 2 || len(g.Edges) != 2 {
			t.Fatal(g)
		}
		if _, ok := g.Sessions["d/w"]; ok {
			t.Fatal("downstream exposed as parent")
		}
	}
}
func TestSourcePolicy(t *testing.T) {
	l := library{cfg: api.Config{Node: "a"}, items: map[string]*snapshot{"a/x": {meta: api.Meta{Version: "v", Readers: []string{"b"}}}}}
	q := api.Query{Session: "a/x", Version: "v", Size: 1}
	if _, e := l.read("b", q); e != nil {
		t.Fatal(e)
	}
	if _, e := l.read("c", q); e == nil {
		t.Fatal("unauthorized")
	}
	q.Version = "old"
	if _, e := l.read("b", q); e == nil {
		t.Fatal("stale")
	}
}

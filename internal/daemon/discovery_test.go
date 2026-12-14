package daemon

import (
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestSeparateCalls(t *testing.T) {
	g := api.Graph{Calls: map[string]api.Invocation{
		"one": {Caller: "a/root", Callee: "b/reused", Prior: []string{"c/sibling"}},
		"two": {Caller: "a/root", Callee: "b/reused"},
	}, Sessions: map[string]api.Meta{"b/reused": {}, "b/free": {}}}
	if out, err := upstream(g, api.Query{Current: "b/free"}, "b"); err != nil || len(out.Sessions) != 0 {
		t.Fatal(out, err)
	}
	if _, err := upstream(g, api.Query{Current: "b/reused"}, "b"); err == nil {
		t.Fatal("ambiguous session")
	}
	for key, n := range map[string]int{"one": 2, "two": 1} {
		tmp, err := upstream(g, api.Query{Invocation: key}, "b")
		if err != nil || len(tmp.Sessions) != n {
			t.Fatal(tmp)
		}
	}
}

func TestLinkedSourceACLAndDedup(t *testing.T) {
	g := api.Graph{Calls: map[string]api.Invocation{"message": {Callee: "b/y", Sources: []string{"a/x", "a/x", "b/y"}}}, Sessions: map[string]api.Meta{"b/y": {}, "a/x": {Readable: false}}}
	got, err := upstream(g, api.Query{Invocation: "message"}, "b")
	if err != nil || len(got.Sessions) != 1 || len(got.Edges) != 1 || got.Edges[0] != [3]string{"b/y", "depends_on", "a/x"} || got.Sessions["a/x"].Readable {
		t.Fatal(got, err)
	}
}

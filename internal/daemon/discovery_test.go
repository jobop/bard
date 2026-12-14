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

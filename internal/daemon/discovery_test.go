package daemon

import (
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestSeparateCalls(t *testing.T) {
	g := api.Graph{Calls: map[string]api.Invocation{
		"one": {Caller: "a/root", Callee: "b/reused", Prior: []string{"c/sibling"}},
		"two": {Caller: "a/root", Callee: "b/reused"},
	}, Edges: [][3]string{{"d/static", "hands_off", "b/reused"}}}
	if selectCall(&g, &api.Query{Current: "b/reused"}) == nil {
		t.Fatal("ambiguous session")
	}
	for key, n := range map[string]int{"one": 3, "two": 2} {
		tmp := g
		q := api.Query{Invocation: key}
		if selectCall(&tmp, &q) != nil || len(upstream(tmp, q.Current).Sessions) != n {
			t.Fatal(tmp)
		}
	}
}

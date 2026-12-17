package daemon

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestIndexedRecallOrderAndRevocation(t *testing.T) {
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "d", Namespace: "team"}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.RecoverTopology(t.TempDir() + "/view"); err != nil {
		t.Fatal(err)
	}
	key := func(n int) string { return fmt.Sprintf("%032x/%016x", 1, n) }
	root, other, current := key(1), key(2), key(3)
	foreign := fmt.Sprintf("%032x/%016x", 2, 1)
	m := api.Meta{Harness: "pi", Readable: true, Version: api.Digest(nil)}
	g := api.Graph{SessionTTLSeconds: 300, Sessions: map[string]api.Meta{
		"a/root": m, "a/other": m, "b/shared": m, "c/peer": m, "d/task": m, "x/foreign": m,
	}, Calls: map[string]api.Invocation{
		root:    {Caller: "a/root", Callee: "b/shared"},
		other:   {Caller: "a/other", Callee: "b/shared"},
		foreign: {Caller: "x/foreign", Callee: "b/shared"},
		key(4):  {Caller: "a/other", Callee: "c/peer"},
		current: {Caller: "b/shared", Callee: "d/task", ParentCalls: []string{root, root, foreign, key(4)}},
	}}
	apply := func(version string) {
		t.Helper()
		g.Version = version
		var buf bytes.Buffer
		if err := api.WriteDirectory(&buf, g, d.index.manifest); err != nil {
			t.Fatal(err)
		}
		if err := d.ingest(&buf, d.index.manifest); err != nil {
			t.Fatal(err)
		}
	}
	apply("initial")
	near := api.RecallStep{Session: "b/shared", Depth: 1}
	far := api.RecallStep{Session: "a/root", Depth: 2, Via: "b/shared"}
	for _, q := range []api.Query{{Invocation: current}, {Current: "d/task"}} {
		view, err := d.current(q)
		if err != nil || !slices.Equal(view.Recall, []api.RecallStep{near, far}) ||
			len(view.Sessions) != 2 || !view.Sessions["a/root"].Readable ||
			!slices.Equal(view.Edges, [][3]string{{"b/shared", "delegates", "d/task"}, {"a/root", "delegates", "b/shared"}}) {
			t.Fatal(view, err)
		}
	}
	deny := func(id, msg string) {
		t.Helper()
		if _, err := d.dispatch(api.Query{Op: "fetch", Invocation: current, Session: id}); err == nil || err.Error() != msg {
			t.Fatalf("fetch %s: %v", id, err)
		}
	}
	for _, id := range []string{"a/other", "c/peer", "x/foreign"} {
		deny(id, "session outside current upstream")
	}
	m.Readable = false
	g.Sessions["a/root"] = m
	apply("revoked")
	deny("a/root", "access denied")
	c := g.Calls[root]
	c.ExpiresAt = time.Now().Unix() - 1
	g.Calls[root] = c
	apply("expired")
	view, err := d.current(api.Query{Invocation: current})
	if err != nil || !slices.Equal(view.Recall, []api.RecallStep{near}) {
		t.Fatal(view, err)
	}
	deny("a/root", "session outside current upstream")
}

func TestRecallTraversesDistinctActivationsBeforeDedup(t *testing.T) {
	// Both deliveries from B are real. Only the earlier one reaches A.
	g := api.Graph{Sessions: map[string]api.Meta{"d/task": {}, "b/shared": {}, "a/root": {}, "x/origin": {}},
		Calls: map[string]api.Invocation{
			"t/start": {Callee: "d/task", Sources: []string{"b/shared"}, ParentCalls: []string{"t/b2", "t/b1"}},
			"t/b1":    {Caller: "a/root", Callee: "b/shared"},
			"t/b2":    {Caller: "x/origin", Callee: "b/shared"},
		}}
	view, err := upstream(g, api.Query{Invocation: "t/start"}, "d")
	if err != nil || !slices.Equal(view.Recall, []api.RecallStep{
		{Session: "b/shared", Depth: 1}, {Session: "x/origin", Depth: 2, Via: "b/shared"}, {Session: "a/root", Depth: 2, Via: "b/shared"},
	}) {
		t.Fatal(view, err)
	}
}

func TestIndexedResumptionBounds(t *testing.T) {
	d, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Node: "d", Namespace: "team"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.RecoverTopology(t.TempDir() + "/view"); err != nil {
		t.Fatal(err)
	}
	key := func(trace, span int) string { return fmt.Sprintf("%032x/%016x", trace, span) }
	prev, peer, next := key(1, 1), key(1, 2), key(2, 3)
	m := api.Meta{Harness: "pi", Readable: true, Version: api.Digest(nil)}
	g := api.Graph{SessionTTLSeconds: 300, Sessions: map[string]api.Meta{"a/design": m, "b/other": m, "c/product": m, "d/same": m},
		Calls: map[string]api.Invocation{
			prev: {Caller: "a/design", Callee: "d/same"},
			peer: {Caller: "b/other", Callee: "d/same"},
			next: {Callee: "d/same", Sources: []string{"c/product"}, Resume: prev, ParentCalls: []string{peer, prev}},
		}}
	check := func(name string, want []string) {
		t.Helper()
		g.Version = name
		var buf bytes.Buffer
		if err := api.WriteDirectory(&buf, g, d.index.manifest); err != nil {
			t.Fatal(err)
		}
		if err := d.ingest(&buf, d.index.manifest); err != nil {
			t.Fatal(err)
		}
		view, err := d.current(api.Query{Invocation: next})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, step := range view.Recall {
			got = append(got, step.Session)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v", name, got)
		}
		if _, err := d.dispatch(api.Query{Op: "fetch", Invocation: next, Session: "b/other"}); err == nil || err.Error() != "session outside current upstream" {
			t.Fatal("unlinked branch not rejected", err)
		}
	}
	check("initial", []string{"c/product", "a/design"})
	c := g.Calls[prev]
	c.Callee = "b/other"
	g.Calls[prev] = c
	check("mismatch", []string{"c/product"})
	c.Callee = "d/same"
	c.ExpiresAt = time.Now().Unix() - 1
	g.Calls[prev] = c
	check("expired", []string{"c/product"})

	// A fresh worker receives one selected message. A different activation
	// of the same producer must not add its independent history.
	first := key(3, 1)
	g.Calls[first] = api.Invocation{Callee: "a/design"}
	selected := api.Invocation{Callee: "c/product", Sources: []string{"a/design"}, Handoff: first, HandoffSession: "a/design", ParentCalls: []string{first}}
	g.Calls[prev] = selected
	g.Calls[peer] = api.Invocation{Callee: "c/product", Prior: []string{"b/other"}}
	consumer := api.Invocation{Callee: "d/same", Sources: []string{"c/product"}, Handoff: prev, HandoffSession: "c/product", ParentCalls: []string{prev, peer}}
	g.Calls[next] = consumer
	check("handoff", []string{"c/product", "a/design"})
	selected.UpstreamDisabled = true
	g.Calls[prev] = selected
	check("disabled ancestor", []string{"c/product"})
	selected.UpstreamDisabled = false
	g.Calls[prev] = selected
	consumer.Sources = nil
	g.Calls[next] = consumer
	check("removed by filter", nil)
	consumer.Sources = []string{"c/product"}
	g.Calls[next] = consumer
	selected.ExpiresAt = time.Now().Unix() - 1
	g.Calls[prev] = selected
	check("expired delivery", nil)
	consumer.Sources = []string{"a/design", "c/product"}
	g.Calls[next] = consumer
	check("independent publication survives expired delivery", []string{"a/design"})
	if _, err := d.dispatch(api.Query{Op: "fetch", Invocation: next, Session: "c/product"}); err == nil || err.Error() != "session outside current upstream" {
		t.Fatal("expired delivery still readable", err)
	}
}

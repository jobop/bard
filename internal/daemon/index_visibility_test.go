package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestIndexVisibilityAndTransactions(t *testing.T) {
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "a", Namespace: "team",
		TopologyPostprocessors: []api.Plugin{
			{Name: "filter", Options: json.RawMessage(`{"mode":"exclude","match":{"hidden":"yes"}}`)},
			{Name: "set", Options: json.RawMessage(`{"values":{"local":"yes"}}`)},
		}}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = d.RecoverTopology(t.TempDir() + "/view"); err != nil {
		t.Fatal(err)
	}
	m := api.Meta{Harness: "pi", Provider: "pi", Count: 1, Readable: true, Version: api.Digest(nil)}
	id := fmt.Sprintf("%032x/%016x", 1, 1)
	second := fmt.Sprintf("%032x/%016x", 1, 2)
	g := api.Graph{SessionTTLSeconds: 300, Version: "first", Sessions: map[string]api.Meta{"a/root": m, "b/old": m, "a/current": m},
		Calls: map[string]api.Invocation{id: {Caller: "a/root", Callee: "a/current", Prior: []string{"b/old"}}}}
	apply := func(ok bool) {
		t.Helper()
		var b bytes.Buffer
		if err := api.WriteDirectory(&b, g, d.index.manifest); err != nil {
			t.Fatal(err)
		}
		if err := d.ingest(&b, d.index.manifest); (err == nil) != ok {
			t.Fatal("unexpected result", err)
		}
	}
	apply(true)
	q := api.Query{Current: "a/current"}
	selected, err := d.current(q)
	if err != nil || len(selected.Sessions) != 2 || selected.Sessions["b/old"].Metadata["local"] != "yes" {
		t.Fatal(err, selected)
	}
	prior, err := d.directoryRead()
	if err != nil {
		t.Fatal(err)
	}
	defer prior.tx.Rollback()
	// Changing a session without touching its call must remove the link.
	hidden := m
	hidden.Metadata = api.Metadata{"hidden": "yes"}
	g.Version = "second"
	g.Sessions["b/old"] = hidden
	apply(true)
	selected, err = d.current(q)
	if err != nil || len(selected.Sessions) != 1 || len(selected.Edges) != 1 {
		t.Fatal(err, selected)
	}
	var old, now bytes.Buffer
	if err = prior.export(&old); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(old.Bytes(), []byte("b/old")) {
		t.Fatal("lost pinned view")
	}
	read, err := d.directoryRead()
	if err != nil {
		t.Fatal(err)
	}
	if err = read.export(&now); err != nil {
		t.Fatal(err)
	}
	read.tx.Rollback()
	var graph api.Graph
	if json.Unmarshal(now.Bytes(), &graph) != nil || bytes.Contains(now.Bytes(), []byte("b/old")) || len(graph.Calls) != 1 {
		t.Fatal(now.String())
	}
	// A processor failure after the SQL transaction starts must roll it back.
	bad := m
	bad.Metadata = api.Metadata{}
	for i := range 32 {
		bad.Metadata[fmt.Sprint(i)] = "x"
	}
	g.Sessions["b/old"] = bad
	g.Version = "rejected"
	apply(false)
	if d.remoteVersion != "second" {
		t.Fatal("committed failed processor")
	}
	g.Sessions["b/old"] = m
	g.Calls[second] = api.Invocation{Callee: "a/current", Caller: "b/old"}
	g.Version = "third"
	apply(true)
	if _, err = d.current(q); err == nil {
		t.Fatal("ambiguous activation")
	}
	q.Invocation = second
	selected, err = d.current(q)
	if err != nil || len(selected.Sessions) != 1 || !selected.Sessions["b/old"].Readable {
		t.Fatal(err, selected)
	}
	active, err := d.localCalls()
	if err != nil || len(active.Calls) != 2 {
		t.Fatal(active, err)
	}
	expired := m
	expired.ExpiresAt = 1
	g.Sessions["b/old"] = expired
	g.Version = "fourth"
	apply(true)
	selected, err = d.current(q)
	if err != nil || len(selected.Sessions) != 0 {
		t.Fatal(err, selected)
	}
}

func TestIndexRejectsIncompleteCommitAndNamespaceChange(t *testing.T) {
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "a", Namespace: "demo"}
	path := t.TempDir() + "/view"
	open := func() *Daemon {
		d, err := New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.RecoverTopology(path); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := open()
	m := api.Meta{Harness: "pi", Provider: "pi", Version: api.Digest(nil), Count: 1}
	g := api.Graph{Version: "one", SessionTTLSeconds: 300, Sessions: map[string]api.Meta{"a/local": m}}
	var buf bytes.Buffer
	if err := api.WriteDirectory(&buf, g, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.ingest(&buf, nil); err != nil {
		t.Fatal(err)
	}
	before := d.index.manifest
	delete(g.Sessions, "a/local")
	g.Version = "two"
	buf.Reset()
	if err := api.WriteDirectory(&buf, g, before); err != nil {
		t.Fatal(err)
	}
	// The deletion has already reached SQLite before the damaged footer.
	partial := bytes.Clone(buf.Bytes())
	partial[len(partial)-3] ^= 1
	if err := d.ingest(bytes.NewReader(partial), before); err == nil {
		t.Fatal("accepted damaged footer")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = open()
	if _, ok, err := d.lookupSession("a/local"); err != nil || !ok || d.remoteVersion != "one" {
		t.Fatal("partial update survived restart", err)
	}
	if err := d.ingest(&buf, d.index.manifest); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.lookupSession("a/local"); err != nil || ok {
		t.Fatal("empty bucket retained a session", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Namespace = "other"
	d = open()
	defer d.Close()
	if d.indexed || d.index.manifest != nil || !d.fetched.IsZero() {
		t.Fatal("reused another namespace's checkpoint")
	}
}

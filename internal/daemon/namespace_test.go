package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/server"
)

// Use one registry, identical IDs on both sides and a shared cache directory.
// A lookup or cache keyed by just the node, session or span would return the wrong bytes.
func TestNamespaceIsolation(t *testing.T) {
	const (
		trace      = "12345678123456781234567812345678"
		root       = "1111111111111111"
		dispatch   = "2222222222222222"
		invocation = trace + "/" + dispatch
		work       = "a/work"
	)
	auth := api.Auth{Mode: "none"}
	reg, err := server.New(api.Config{Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	srv := httptest.NewServer(reg)
	defer srv.Close()
	cache := t.TempDir() + "/cache"
	start := func(namespace, node, mode string) *Daemon {
		t.Helper()
		d, err := New(api.Config{Server: strings.TrimPrefix(srv.URL, "http://"), Node: node, Namespace: namespace, Auth: auth, CacheDir: cache, SubscriptionMode: mode}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	publish := func(d *Daemon, endpoint string, events ...api.Observation) {
		t.Helper()
		for i := range events {
			events[i].Trace, events[i].Harness, events[i].RecordedAt = trace, "pi", time.Now().Unix()
		}
		rows, err := d.catalog()
		if err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err := d.registry("/register", api.Registration{Address: strings.TrimPrefix(endpoint, "http://"), Sessions: rows, Observations: events}, &ok); err != nil || !ok {
			t.Fatal(err, ok)
		}
	}
	readers := map[string]*Daemon{}
	endpoints := map[string]string{}
	for _, space := range []string{"red", "blue", "default"} {
		a, b := start(space, "a", ""), start(space, "b", "")
		readers[space] = b
		source := httptest.NewServer(http.HandlerFunc(a.Remote))
		t.Cleanup(source.Close)
		endpoints[space] = source.URL
		a.lib.items[work] = cacheSample(space)
		a.lib.items["a/"+space] = cacheSample("only-" + space)
		b.lib.items["b/result"] = cacheSample("consumer")
		publish(b, "localhost:8080", api.Observation{Kind: "open", Session: "b/result", Parent: dispatch, Span: "3333333333333333"})
		if space == "blue" {
			// A matching dispatch already exists, but only in red.
			b.syncGraph()
			if b.failed || b.graph.Calls[invocation].Caller != "" {
				t.Fatal("joined another namespace's pending dispatch", b.graph)
			}
		}
		publish(a, source.URL, api.Observation{Kind: "open", Session: work, Span: root}, api.Observation{Kind: "dispatch", Session: work, Parent: root, Span: dispatch, Sequence: 1})
	}
	paths := map[string]bool{}
	for space, b := range readers {
		b.syncGraph()
		g, err := b.current(api.Query{Invocation: invocation})
		if err != nil || len(g.Sessions) != 1 || g.Sessions[work].Version != api.Digest([]byte(space)) {
			t.Fatal(space, g, err)
		}
		got, err := b.dispatch(api.Query{Op: "fetch", Session: work, Invocation: invocation})
		if err != nil {
			t.Fatal(err)
		}
		f := got.(File)
		body, err := os.ReadFile(f.Path)
		if err != nil || string(body) != space || paths[f.Path] {
			t.Fatal(space, f, string(body), err)
		}
		paths[f.Path] = true
		full := start(space, "b", "full")
		full.syncGraph()
		if full.failed || len(full.graph.Sessions) != 3 || full.graph.Sessions[work].Version != f.Version {
			t.Fatal(space, full.graph)
		}
		for other, endpoint := range endpoints {
			if space == other {
				continue
			}
			if _, err := b.fetch(api.Query{Session: "a/" + other}); err == nil {
				t.Fatal("foreign known ID", space, other)
			}
			if _, ok := full.graph.Sessions["a/"+other]; ok {
				t.Fatal("foreign full subscription", space, other)
			}
			resp, err := b.control.Get(endpoint + api.Files + work)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatal("foreign direct read", space, other, resp.StatusCode)
			}
		}
	}
}

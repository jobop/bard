package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func subscribe(t *testing.T, s *Registry, n, since string, q api.Query) api.Graph {
	t.Helper()
	path := "/topology/related?since=" + since
	if q.Session != "" {
		path = "/topology/lookup"
	}
	raw, _ := json.Marshal(q)
	r := httptest.NewRequest("POST", path, bytes.NewReader(raw))
	w := httptest.NewRecorder()
	s.subscription(w, r, n, "test")
	var g api.Graph
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &g) != nil || g.Version == "" {
		t.Error(w.Code, w.Body)
	}
	return g
}

func TestRelatedVisibility(t *testing.T) {
	s := testDirectory(t, "mtls")
	now := time.Now().Unix()
	event := func(id, kind, span, parent string, seq int64) api.Observation {
		return api.Observation{Session: id, Kind: kind, Span: span, Parent: parent, Trace: "t", Harness: "pi", RecordedAt: now, Sequence: seq}
	}
	a, b, c := s.nodes["test/a"], s.nodes["test/b"], s.nodes["test/c"]
	a.Observations = []api.Observation{event("a/root", "open", "root", "", 0)}
	b.Observations = []api.Observation{event("b/first", "open", "first", "one", 0)}
	c.Observations = []api.Observation{event("c/end", "open", "end", "two", 0)}
	b.Address = "source:123"
	secret := api.Meta{Description: "private", Harness: "pi", Readers: []string{"c"}, Metadata: api.Metadata{"role": "review"}}
	b.Sessions = map[string]api.Meta{"b/first": secret, "b/other": secret}
	s.nodes["test/a"], s.nodes["test/b"], s.nodes["test/c"] = a, b, c
	view := func(node, ver string) api.Graph { return subscribe(t, s, node, ver, api.Query{}) }
	pending := view("a", "")
	if !slices.Equal(pending.PendingParents, []string{"t/one", "t/two"}) || len(pending.Sessions) != 1 {
		t.Fatal(pending)
	}
	a.Observations = append(a.Observations, event("a/root", "dispatch", "one", "root", 1), event("a/root", "dispatch", "two", "root", 3))
	s.nodes["test/a"] = a
	s.bump("test")
	parallel := view("c", "")
	if len(parallel.Calls) != 1 || len(parallel.Sessions) != 2 || len(parallel.Calls["t/two"].Prior) != 0 {
		t.Fatal(parallel)
	}
	a.Observations = append(a.Observations, event("a/root", "receive", "receipt", "one", 4))
	s.nodes["test/a"] = a
	s.bump("test")
	if !view("c", parallel.Version).Unchanged {
		t.Fatal("late receipt rewrote history")
	}
	a.Observations = append(a.Observations, event("a/root", "dispatch", "three", "root", 5))
	c.Observations = append(c.Observations, event("c/end", "open", "again", "three", 0))
	s.nodes["test/a"], s.nodes["test/c"] = a, c
	s.bump("test")
	serial := view("c", parallel.Version)
	if len(serial.Sessions) != 3 || len(serial.Calls) != 2 || !slices.Equal(serial.Calls["t/three"].Prior, []string{"b/first"}) || len(serial.Calls["t/two"].Prior) != 0 || !serial.Sessions["b/first"].Readable {
		t.Fatal(serial)
	}
	if len(readTopology(t, s, "c", "").Sessions) != 4 {
		t.Fatal("full view was narrowed")
	}
	expanded := subscribe(t, s, "c", "", api.Query{Session: "b/first", Op: "topology"})
	if len(expanded.Calls) != 1 || expanded.Calls["t/one"].Callee != "b/first" || len(expanded.Sessions) != 2 {
		t.Fatal(expanded)
	}
	if !view("c", serial.Version).Unchanged {
		t.Fatal("lookup changed subscription")
	}
	secret.Readers = nil
	b.Sessions = map[string]api.Meta{"b/first": secret}
	s.nodes["test/b"] = b
	s.bump("test")
	revoked := view("c", serial.Version)
	for _, g := range []api.Graph{revoked, subscribe(t, s, "c", "", api.Query{Session: "b/first", Op: "fetch"})} {
		m, ok := g.Sessions["b/first"]
		if !ok || m.Readable || m.Address != "" || m.Description != "" || m.Metadata != nil || m.Readers != nil {
			t.Fatal("revoked", g)
		}
	}
	b.Observations = nil
	s.nodes["test/b"] = b
	s.bump("test")
	gone := view("c", revoked.Version)
	if _, ok := gone.Sessions["b/first"]; ok || len(gone.Sessions) != 2 || len(gone.Calls["t/three"].Prior) > 0 {
		t.Fatal(gone)
	}
}

func TestRelatedConcurrentExpiry(t *testing.T) {
	s := testDirectory(t, "none")
	l := s.nodes["test/a"]
	l.Sessions = map[string]api.Meta{"a/only": {Harness: "pi", ExpiresAt: time.Now().Unix() + 60}}
	s.nodes["test/a"] = l
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, node := range []string{"a", "b", "c"} {
				g := subscribe(t, s, node, "", api.Query{})
				if (len(g.Sessions) > 0) != (node == "a") {
					t.Error(g)
				}
			}
		}()
	}
	wg.Wait()
	x := s.routes["test"]
	if x.next != l.Sessions["a/only"].ExpiresAt {
		t.Fatal("missing local expiry")
	}
	// Simulate a retention boundary without waiting for the lease to expire.
	x.next = time.Now().Unix()
	l.Sessions = map[string]api.Meta{"a/only": {Harness: "pi", ExpiresAt: x.next}}
	s.nodes["test/a"] = l
	old, _ := x.versions.Load("a")
	g := subscribe(t, s, "a", old.(string), api.Query{})
	if g.Unchanged || len(g.Sessions) != 0 {
		t.Fatal(g)
	}
}

func TestRelatedKeepsExactAncestorInvocation(t *testing.T) {
	s := testDirectory(t, "mtls")
	now := time.Now().Unix()
	emit := func(session, kind, span, parent string) {
		n := "test/" + sessionOwner(session)
		l := s.nodes[n]
		l.Observations = append(l.Observations, api.Observation{
			Harness: "pi", Trace: "t", Session: session, Kind: kind,
			Span: span, Parent: parent, RecordedAt: now,
		})
		s.nodes[n] = l
	}
	emit("a/root", "open", "root", "")
	emit("a/root", "dispatch", "ab", "root")
	emit("b/shared", "open", "b1", "ab")
	emit("b/shared", "dispatch", "bd", "b1")
	emit("c/d", "open", "d", "bd")
	// An independent activation of the same session in the same trace.
	emit("a/other", "open", "other", "")
	emit("a/other", "dispatch", "xb", "other")
	emit("b/shared", "open", "b2", "xb")
	emit("b/shared", "dispatch", "be", "b2")
	emit("c/e", "open", "e", "be")
	emit("a/root", "dispatch", "side", "root")
	emit("b/parallel", "open", "parallel", "side")
	l := s.nodes["test/a"]
	l.Address = "origin:1234"
	l.Sessions = map[string]api.Meta{"a/root": {Harness: "pi", Description: "original", Readers: []string{"c"}}}
	s.nodes["test/a"] = l
	g := subscribe(t, s, "c", "", api.Query{})
	if !slices.Equal(g.Calls["t/bd"].ParentCalls, []string{"t/ab"}) ||
		!slices.Equal(g.Calls["t/be"].ParentCalls, []string{"t/xb"}) ||
		len(g.Calls) != 4 || !g.Sessions["a/root"].Readable {
		t.Fatal(g)
	}
	if _, found := g.Sessions["b/parallel"]; found {
		t.Fatal("unrelated branch in descendant subscription")
	}
	l.Sessions = map[string]api.Meta{"a/root": {Harness: "pi", Description: "original"}}
	s.nodes["test/a"] = l
	s.bump("test")
	revoked := subscribe(t, s, "c", g.Version, api.Query{})
	if m, ok := revoked.Sessions["a/root"]; !ok || m.Readable || m.Description != "" || m.Address != "" {
		t.Fatal("ancestor revocation not reflected in subscription", revoked)
	}
}

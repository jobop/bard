package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func testDirectory(t *testing.T) *Registry {
	t.Helper()
	cfg := api.Config{}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b", "c"} {
		s.nodes["test/"+n] = lease{until: time.Now().Add(time.Hour)}
	}
	return s
}

func readTopology(t *testing.T, s *Registry, n, since string) api.Graph {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/topology?since="+since, nil)
	s.topology(w, r, n, "test", false)
	var g api.Graph
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &g) != nil {
		t.Fatal(w.Code, w.Body)
	}
	return g
}

func TestCachedViewsRespectACLAndRevocation(t *testing.T) {
	s := testDirectory(t)
	publish := func(readers []string) {
		m := api.Meta{Harness: "pi", Provider: "pi", Readers: readers, Description: "private", Metadata: api.Metadata{"project": "hidden"}}
		s.nodes["test/a"] = lease{until: time.Now().Add(time.Hour), Registration: api.Registration{Sessions: map[string]api.Meta{"a/job": m}}}
		s.revisions["test"]++
	}
	publish([]string{"b"})
	b := readTopology(t, s, "b", "")
	if !b.Sessions["a/job"].Readable || !readTopology(t, s, "b", b.Version).Unchanged {
		t.Fatal(b)
	}
	denied := func(node string) {
		g := readTopology(t, s, node, b.Version)
		m, ok := g.Sessions["a/job"]
		if !ok || g.Unchanged || m.Readable || m.Address != "" || m.Description != "" || m.Metadata != nil || m.Readers != nil {
			t.Fatal("leaked cached projection", g)
		}
	}
	denied("c")
	denied("c")
	publish([]string{"a"})
	denied("b")
	if len(s.responses.views) != 2 {
		t.Fatal("expected a bounded entry per viewer")
	}
}

func TestCachedViewsRefreshMetadata(t *testing.T) {
	s := testDirectory(t)
	publish := func(description string) {
		m := api.Meta{Harness: "pi", Provider: "pi", Description: description}
		s.nodes["test/a"] = lease{until: time.Now().Add(time.Hour), Registration: api.Registration{Sessions: map[string]api.Meta{"a/job": m}}}
		s.revisions["test"]++
	}
	publish("first")
	b := readTopology(t, s, "b", "")
	if !b.Sessions["a/job"].Readable || !readTopology(t, s, "b", b.Version).Unchanged {
		t.Fatal(b)
	}
	publish("second")
	if g := readTopology(t, s, "c", b.Version); g.Unchanged || g.Sessions["a/job"].Description != "second" {
		t.Fatal(g)
	}
}

func TestCachedParentHintsArePrivateEvenWithoutAuth(t *testing.T) {
	s := testDirectory(t)
	a := s.nodes["test/a"]
	a.Observations = []api.Observation{
		{Kind: "open", Trace: "t", Span: "root", Session: "a/root", Harness: "pi", RecordedAt: time.Now().Unix()},
		{Kind: "open", Trace: "t", Span: "child", Parent: "pending", Session: "b/worker", Harness: "pi", RecordedAt: time.Now().Unix()},
	}
	s.nodes["test/a"] = a
	c := readTopology(t, s, "c", "")
	g := readTopology(t, s, "a", c.Version)
	if g.Unchanged || !slices.Equal(g.PendingParents, []string{"t/pending"}) {
		t.Fatal(g)
	}
	if other := readTopology(t, s, "c", g.Version); other.Unchanged || len(other.PendingParents) != 0 {
		t.Fatal(other)
	}
}

func TestCacheExpiryAndDelayedBuilder(t *testing.T) {
	s := testDirectory(t)
	localRequest(t, s, "a", "/register", firstReport, 200)
	old := s.liveRows("test")
	flight := viewBuild{base: s.directoryVersion("test"), viewKey: viewKey{namespace: "test"}}
	s.responses.begin(flight)
	localRequest(t, s, "a", "/register", `{"sessions":{"a/job":{"harness":"pi","provider":"pi","count":1,"version":"`+api.Digest(nil)+`"}}}`, 200)
	current := readTopology(t, s, "b", "")
	s.renderTopology(httptest.NewRecorder(), "b", "test", false, time.Now().Unix(), old, nil, flight, true, nil)
	if len(s.responses.building) > 0 || !readTopology(t, s, "b", current.Version).Unchanged || readTopology(t, s, "c", "").Sessions["a/job"].Version != api.Digest(nil) {
		t.Fatal("late builder replaced the new view")
	}
	if len(s.responses.views) != 1 {
		t.Fatal("public views should share one entry")
	}
	s.expireLeases(time.Now().Add(366 * 24 * time.Hour))
	localRequest(t, s, "a", "/topology", "", 200)
	if g := readTopology(t, s, "c", current.Version); g.Unchanged || len(g.Sessions) != 0 {
		t.Fatal("expired lease served", g)
	}
}

func TestCacheArchiveDeadlines(t *testing.T) {
	s := testDirectory(t)
	s.cfg.Archives = map[string]string{"test": "archive:1234"}
	m := api.Meta{Harness: "pi", Provider: "pi", ExpiresAt: 100}
	live := []liveInput{{owner: "a", reg: api.Registration{Sessions: map[string]api.Meta{"a/job": m}}}}
	m.ExpiresAt = 110
	m.Address = "archive:1234"
	m.Retrieval = "http"
	saved := []archiveInput{{id: "a/job", record: archived{Meta: m}}}
	view := func(now int64) (api.Graph, ageWindow) {
		g, w, err := s.buildView("b", "test", "v1", false, now, live, saved)
		if err != nil {
			t.Fatal(err)
		}
		return g, w
	}
	a, w := view(99)
	b, x := view(100)
	c, _ := view(110)
	if a.Sessions["a/job"].Address != "archive:1234" || b.Sessions["a/job"].Address != "archive:1234" || len(c.Sessions) != 0 || w.next != 110 || x.next != 110 || a.Version != b.Version || b.Version == c.Version {
		t.Fatal("incorrect expiry boundaries", a, b, c, w, x)
	}
}

func TestCacheDegradedAndRecovery(t *testing.T) {
	s := isolatedReplica(t, t.TempDir(), "policy", false)
	localRequest(t, s, "a", "/register", firstReport, 200)
	s.shared.healthy.Store(time.Now().UnixNano())
	v := readTopology(t, s, "a", "")
	if v.Degraded {
		t.Fatal(v)
	}
	s.shared.readOnly.Store(true)
	if !readTopology(t, s, "a", "").Degraded || !readTopology(t, s, "a", v.Version).Degraded {
		t.Fatal("cached healthy reply")
	}
	s.shared.readOnly.Store(false)
	if readTopology(t, s, "a", "").Degraded {
		t.Fatal("cached degraded reply")
	}
}

func TestTopologyCacheEviction(t *testing.T) {
	var c topologyCache
	for i := range maxTopologyViews + 1 {
		c.put(&cachedView{key: viewKey{namespace: fmt.Sprint(i)}, base: "v", body: []byte("abc")})
	}
	if len(c.views) != maxTopologyViews || c.get(viewKey{namespace: "0"}, "v") != nil || c.bytes != maxTopologyViews*3 {
		t.Fatal(len(c.views), c.bytes)
	}
	// Use a shared backing array to exercise the byte budget without a large heap.
	buf := make([]byte, 1<<20)
	for i := range 40 {
		c.put(&cachedView{key: viewKey{namespace: fmt.Sprint(i)}, base: "v", body: buf})
	}
	if c.bytes != maxTopologyBytes || len(c.views) != 32 || c.get(viewKey{namespace: "39"}, "old") != nil {
		t.Fatal(c.bytes, len(c.views))
	}
}

func TestParallelTopologyRefresh(t *testing.T) {
	s := testDirectory(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 20 {
				path, body := "/topology", ""
				if i == 0 {
					path, body = "/register", firstReport
				}
				r := httptest.NewRequest("POST", path, bytes.NewBufferString(body))
				r.Header.Set("Bard-Namespace", "test")
				r.Header.Set("Bard-Node", "a")
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
					t.Error(w.Code, w.Body)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(s.responses.building) != 0 {
		t.Fatal("leaked in-flight builds")
	}
}

func TestCacheFilterNamespaceAndWebProjection(t *testing.T) {
	s, err := New(api.Config{
		Auth: api.Auth{Mode: "none"}, Namespace: "test",
		TopologyFilters: []api.Plugin{{Name: "set", Options: json.RawMessage(`{"node":"b","values":{"view":"b"}}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		s.nodes["test/"+n] = lease{until: time.Now().Add(time.Hour)}
	}
	a := s.nodes["test/a"]
	a.Sessions = map[string]api.Meta{"a/x": {Harness: "pi", Provider: "pi", Description: "hidden from web"}}
	s.nodes["test/a"] = a
	b := readTopology(t, s, "b", "")
	other := readTopology(t, s, "a", b.Version)
	if b.Sessions["a/x"].Metadata["view"] != "b" || other.Unchanged || len(other.Sessions["a/x"].Metadata) != 0 {
		t.Fatal("plugin output crossed identities", b, other)
	}
	if !readTopology(t, s, "b", b.Version+"&x=y").Unchanged {
		t.Fatal("multiple query parameters disabled the version check")
	}
	w := httptest.NewRecorder()
	s.WithWeb().ServeHTTP(w, httptest.NewRequest("GET", "/web/data?node=b", nil))
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("a/x")) || bytes.Contains(w.Body.Bytes(), []byte("hidden from web")) || bytes.Contains(w.Body.Bytes(), []byte("private:1234")) {
		t.Fatal("web used a full response", w.Body)
	}
}

func TestCacheCoalescesColdReaders(t *testing.T) {
	s := testDirectory(t)
	key := viewBuild{viewKey: viewKey{namespace: "test"}, base: s.directoryVersion("test")}
	done, leader := s.responses.begin(key)
	if !leader {
		t.Fatal("missing cold builder")
	}
	wait, second := s.responses.begin(key)
	if second || wait != done {
		t.Fatal("duplicate builder")
	}
	// A cancelled follower must neither close the leader's channel nor publish.
	req := httptest.NewRequest("POST", "/topology", nil)
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	w := httptest.NewRecorder()
	s.topology(w, req.WithContext(ctx), "a", "test", false)
	if len(s.responses.views) != 0 || w.Body.Len() != 0 {
		t.Fatal("cancelled request built a view")
	}
	s.responses.finish(key)
	select {
	case <-wait:
	default:
		t.Fatal("builder did not release waiters")
	}
}

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
)

func TestNamespaceDirectSDK(t *testing.T) {
	s, err := New(api.Config{Archives: map[string]string{"prod": "store:7401"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	post := func(ns, path string, value any, want int) discovery.Delivery {
		data, _ := json.Marshal(value)
		r := httptest.NewRequest("POST", path, bytes.NewReader(data))
		r.Header.Set("Bard-Node", "team")
		r.Header.Set("Bard-Namespace", ns)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var d discovery.Delivery
		if w.Code != want || want == 200 && json.Unmarshal(w.Body.Bytes(), &d) != nil {
			t.Errorf("%s: got %d %s, want %d", path, w.Code, w.Body.String(), want)
		}
		return d
	}
	// Neither endpoint accepts a session payload on the metadata path.
	for _, path := range []string{"/sdk/prepare", "/sdk/lifecycle", "/sdk/upstream"} {
		post("prod", path, map[string]string{"data": "private snapshot"}, 400)
	}
	const route = "/sdk/lifecycle"
	req := sdkEvent{Lifecycle: discovery.Lifecycle{Op: "open", Alias: "root", Harness: "x-app"},
		Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Span: "1111111111111111", RecordedAt: time.Now().Unix()}
	root := post("prod", route, req, 200)
	req.Op, req.Headers = "dispatch", root.Headers
	post("prod", route, req, 400)
	const total = 24
	var wg sync.WaitGroup
	for i := range total {
		wg.Add(1)
		go func() {
			defer wg.Done()
			send := req
			send.Span = fmt.Sprintf("%016x", i+1)
			send.Sequence = int64(i + 1)
			receipt := send
			receipt.Op = "receive"
			receipt.Span = fmt.Sprintf("%016x", total+i+1)
			receipt.Sequence += total
			receipt.Headers = map[string]string{"traceparent": "00-" + send.Trace + "-" + send.Span + "-00"}
			first := post("prod", route, receipt, 200)
			post("prod", route, send, 200)
			if again := post("prod", route, receipt, 200); again.Span != first.Span {
				t.Error("changed receipt")
			}
		}()
	}
	wg.Wait()
	q := api.Recovery{Session: root.Session, Harness: req.Harness, Anchor: root.Span}
	if _, err := s.activationRows("team", "dev", q); err == nil {
		t.Fatal("cross-namespace recovery")
	}
	rows, err := s.activationRows("team", "prod", q)
	if err != nil || len(rows) != 1+2*total || len(s.nodes) != len(rows) {
		t.Fatal(err, len(rows), len(s.nodes))
	}
	for i, e := range rows {
		if int64(i) != e.Sequence {
			t.Fatal("sequence gap", e)
		}
	}
}

func TestReportSplitAtomicAndReplay(t *testing.T) {
	dir := t.TempDir()
	s := isolatedReplica(t, dir, "events", false)
	e := api.Observation{Session: "a/root", Harness: "pi", Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Span: "1111111111111111", RecordedAt: time.Now().Unix(), Kind: "open"}
	send := func(stamp int64, status int, events ...api.Observation) {
		data, _ := json.Marshal(api.Registration{Stamp: stamp, Observations: events})
		localRequest(t, s, "a", "/register", string(data), status)
	}
	send(1, 507, e)
	if s.shared.pending.Load() != 0 || len(s.nodes) > 0 {
		t.Fatal("partial WAL admission")
	}
	s.shared.maxPending = 3
	send(1, 200, e, e)
	d := e
	d.Kind, d.Parent, d.Span, d.Sequence = "dispatch", e.Span, "2222222222222222", 1
	send(2, 200, d)
	send(3, 200, e, d)
	if err := s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = isolatedReplica(t, dir, "events", true)
	if len(s.nodes) != 3 || len(s.nodes["test/a"].Observations) != 0 {
		t.Fatal("descriptor retained replaceable history")
	}
	rows, err := s.activationRows("a", "test", api.Recovery{Session: e.Session, Harness: e.Harness, Anchor: e.Trace + "/" + e.Span})
	if err != nil || len(rows) != 2 {
		t.Fatal(err, rows)
	}
}

func TestMaximumObservationReportFitsDefaultQueue(t *testing.T) {
	s := replicaWithLimit(t, t.TempDir(), "capacity", false, 0)
	now := time.Now().Unix()
	events := make([]api.Observation, api.MaxObservations)
	for i := range events {
		events[i] = api.Observation{Kind: "open", Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Span: fmt.Sprintf("%016x", i+1), Session: "a/root", Harness: "pi", RecordedAt: now}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Bard-Node", "a")
		r.Header.Set("Bard-Namespace", "test")
		s.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var ok bool
	if err := api.Call(srv.Client(), srv.URL+"/register", api.Registration{Stamp: 1, Observations: events}, &ok); err != nil || !ok {
		t.Fatal("full paged report failed", err)
	}
	if n := s.shared.pending.Load(); n != api.MaxObservations+1 {
		t.Fatal("incomplete pending event set", n)
	}
}

func TestSDKDispatchAndOpenOnSeparateReplicas(t *testing.T) {
	replica := func(dir string, warm bool) *Registry {
		s := replicaWithLimit(t, dir, "policy", warm, 8)
		s.cfg.CallTTLSeconds = 60
		return s
	}
	a, b := replica(t.TempDir(), false), replica(t.TempDir(), false)
	now := time.Now().Unix()
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	send := func(s *Registry, node, alias, op, span string, at, sequence int64, parent discovery.Delivery) discovery.Delivery {
		t.Helper()
		event := sdkEvent{Lifecycle: discovery.Lifecycle{Op: op, Alias: alias, Harness: "x-app", Headers: parent.Headers},
			Trace: trace, Span: span, Sequence: sequence, RecordedAt: at}
		body := localRequest(t, s, node, "/sdk/lifecycle", requestJSON(t, event), 200)
		var delivery discovery.Delivery
		if err := json.Unmarshal([]byte(body), &delivery); err != nil {
			t.Fatal(err)
		}
		return delivery
	}
	root := send(a, "a", "root", "open", "1111111111111111", now-40, 0, discovery.Delivery{})
	first := send(b, "a", "root", "dispatch", "2222222222222222", now-35, 1, root)
	send(b, "b", "first", "open", "3333333333333333", now-35, 0, first)
	last := send(b, "a", "root", "dispatch", "4444444444444444", now-5, 2, root)
	send(b, "c", "last", "open", "5555555555555555", now-5, 0, last)
	send(b, "a", "root", "dispatch", "4444444444444444", now, 2, root)
	// A cold replica pulls the dispatch before the caller's open.
	dir := t.TempDir()
	r := replica(dir, false)
	for _, src := range []*Registry{b, a} {
		rows, err := readLocal(src.shared.local, "pending", 0)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.mergeDirectory(false, rows); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	r = replica(dir, true)
	view := func(at int64) api.Graph {
		t.Helper()
		r.reclaim(time.Unix(at, 0))
		live := r.liveRows("test")
		g, _, err := r.buildView("a", "test", "base", false, at, live, nil)
		x := &routingIndex{}
		r.buildRoutes(x, "test", at, live, nil)
		if err != nil || len(g.Calls) != len(x.joined.Calls) || len(g.Sessions) != len(x.joined.Sessions) {
			t.Fatal(err, g, x.joined)
		}
		return g
	}
	if g := view(now); len(g.Calls) != 2 {
		t.Fatal(g)
	}
	if g := view(now + 30); len(g.Calls) != 1 || g.Calls[last.Span].ExpiresAt != now+55 || len(g.Sessions) != 2 || len(g.PendingParents) != 0 {
		t.Fatal("lost live dispatch or retained older call", g)
	}
	if g := view(now + 55); len(g.Sessions)+len(g.Calls)+len(g.PendingParents) != 0 {
		t.Fatal("expired evidence became visible", g)
	}
	if g := view(now + 120); len(r.nodes) != 0 {
		t.Fatal("witness cleanup", g, r.nodes)
	}
}

func TestSDKWitnessCannotSupplyAnotherTrace(t *testing.T) {
	open := api.Observation{Kind: "open", Session: "a/task", Harness: "pi", Span: "root", Trace: "old", RecordedAt: 10}
	d := api.Observation{Kind: "dispatch", Session: open.Session, Harness: open.Harness, Parent: open.Span, Trace: "other", RecordedAt: 19}
	reg := api.Registration{Observations: []api.Observation{open}}
	if got := streamDeadline(reg, time.Unix(15, 0), 10, 60, false); got.Unix() != 20 {
		t.Fatal("normal report gained extra retention", got)
	}
	live := []liveInput{{openUntil: 20, reg: reg}, {reg: api.Registration{Observations: []api.Observation{d}}}}
	s, err := New(api.Config{CallTTLSeconds: 10})
	if err != nil {
		t.Fatal(err)
	}
	before, w, err := s.buildView("a", "test", "same", false, 19, live, nil)
	if err != nil || w.next != 20 || len(before.Sessions) != 1 {
		t.Fatal(err, before, w)
	}
	after, _, err := s.buildView("a", "test", "same", false, 20, live, nil)
	if err != nil || after.Version == before.Version || len(after.Sessions) != 0 {
		t.Fatal(err, after)
	}
}

func TestSDKWitnessIsNotAnOrphanHintOrFreshActivation(t *testing.T) {
	s, err := New(api.Config{CallTTLSeconds: 10})
	if err != nil {
		t.Fatal(err)
	}
	anchor := api.Observation{Kind: "open", Session: "a/watch", Harness: "pi", Trace: "t", Span: "watch", RecordedAt: 18}
	root := api.Observation{Kind: "open", Session: "b/root", Harness: "pi", Trace: "t", Span: "root", Parent: "old", RecordedAt: 10}
	send := api.Observation{Kind: "dispatch", Session: root.Session, Harness: "pi", Trace: "t", Span: "call", Parent: root.Span, RecordedAt: 19}
	child := api.Observation{Kind: "open", Session: "c/work", Harness: "pi", Trace: "t", Span: "child", Parent: send.Span, RecordedAt: 20}
	live := []liveInput{{openUntil: 20, reg: api.Registration{Observations: []api.Observation{root}}},
		{reg: api.Registration{Observations: []api.Observation{anchor, send, child}}}}
	g, _, err := s.buildView("a", "test", "v", false, 20, live, nil)
	if err != nil || len(g.Calls) != 1 || len(g.PendingParents) != 0 {
		t.Errorf("expired upstream parent reappeared: %v %+v", err, g)
	}
	live[1].reg.Observations[1].RecordedAt = 20
	g, _, err = s.buildView("a", "test", "v", false, 21, live, nil)
	if err != nil || len(g.Calls) != 0 {
		t.Errorf("fresh dispatch used expired activation: %v %+v", err, g)
	}
}

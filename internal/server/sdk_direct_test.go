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
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Archives: map[string]string{"prod": "store:7401"}})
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

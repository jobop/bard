package daemon

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/server"
)

func TestSourceIndexReadAndRotation(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/session"
	cfg := api.Config{Node: "a", StoreAddress: "store:8090", Namespace: "t", Sessions: map[string]api.Spec{"work": {Harness: "pi", Native: true, Path: path, Readers: []string{"b"}}}}
	write := func(name string) {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("{\"type\":\"session\",\"id\":%q}\n", name)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *Daemon {
		d, err := New(cfg, &tls.Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err = d.RecoverSources(dir + "/node"); err != nil || d.lib.sourceDB == nil {
			t.Fatal(err)
		}
		return d
	}
	write("first")
	d := start()
	if !d.lib.refresh() {
		t.Fatal("first scan")
	}
	if err := d.lib.persistSources(); err != nil {
		t.Fatal(err)
	}
	if err := d.Discovery.Flush(); err != nil {
		t.Fatal(err)
	}
	q := api.Query{Session: "a/work", Version: d.lib.items["a/work"].meta.Version}
	if d.lib.items[q.Session].data != nil {
		t.Fatal("resident body")
	}
	d.Close()
	d = start()
	if len(d.lib.items) != 1 || d.lib.refresh() {
		t.Fatal("warm restore missed")
	}
	data, meta, err := d.prepareUpload(q.Session)
	if err != nil || !bytes.Contains(data, []byte("first")) || meta.Version != q.Version || d.lib.items[q.Session].data != nil {
		t.Fatal(err)
	}
	write("changed-before-refresh")
	if _, updated, err := d.prepareUpload(q.Session); err != nil || updated.Version == q.Version {
		t.Fatal("published stale bytes", err)
	}
	d.Close()
	d = start()
	if len(d.lib.items) != 0 || !d.lib.refresh() {
		t.Fatal("rotation not detected")
	}
	if err = d.lib.persistSources(); err != nil {
		t.Fatal(err)
	}
	d.Close()
	spec := cfg.Sessions["work"]
	spec.Readers = nil
	cfg.Sessions["work"] = spec
	d = start()
	defer d.Close()
	if len(d.lib.items) > 0 {
		t.Fatal("reused old ACL")
	}
	d.lib.refresh()
	if _, err = d.lib.read("b", api.Query{Session: "a/work"}); err == nil {
		t.Fatal("revoked grant reused")
	}
	d.lib.setLeases(map[string]int64{"a/work": 1}, 2)
	if err = d.lib.persistSources(); err != nil || len(d.lib.sourceDB.saved) != 0 {
		t.Fatal("expired row retained", err)
	}
}

func TestIncrementalRegistrationRecovery(t *testing.T) {
	var drop atomic.Bool
	var full, deltas, lastSize atomic.Int64
	var current atomic.Pointer[server.Registry]
	reset := func() {
		s, err := server.New(api.Config{Auth: api.Auth{Mode: "none"}})
		if err != nil {
			t.Fatal(err)
		}
		current.Store(s)
	}
	reset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register":
			full.Add(1)
		case "/register/delta":
			deltas.Add(1)
			lastSize.Store(r.ContentLength)
			if drop.Swap(false) {
				// Commit on the server, then lose the ACK before the caller can see it.
				sink := httptest.NewRecorder()
				current.Load().ServeHTTP(sink, r)
				if sink.Code != 200 {
					t.Errorf("patch was not committed: %d", sink.Code)
				}
				http.Error(w, "lost reply", 503)
				return
			}
		}
		current.Load().ServeHTTP(w, r)
	}))
	defer srv.Close()
	cfg := api.Config{Node: "a", Namespace: "t", Auth: api.Auth{Mode: "none"}, Server: strings.TrimPrefix(srv.URL, "http://")}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const count = 512
	var stages []api.Observation
	for i := range count {
		id := fmt.Sprintf("a/task%d", i)
		d.lib.items[id] = &snapshot{meta: api.Meta{Harness: "pi", Provider: "pi", Count: 1, Version: api.Digest([]byte(id)), StartedAt: time.Now().Unix()}}
		stages = append(stages, api.Observation{Session: id, Trace: fmt.Sprintf("%032x", i+1), Span: "1111111111111111", Kind: "open", Harness: "pi", RecordedAt: time.Now().Unix()})
	}
	var lease atomic.Int64
	report := func(stamp int64) error {
		rows, _ := d.catalog()
		return d.register(&lease, &api.Registration{Sessions: rows, Stamp: stamp, Observations: stages})
	}
	if err = report(1); err != nil {
		t.Fatal(err)
	}
	delete(d.lib.items, "a/task0")
	stages = stages[1:]
	d.lib.items["a/task1"].meta.Count = 2
	if err = report(2); err != nil || full.Load() != 1 || deltas.Load() != 1 || lastSize.Load() > 1024 {
		t.Fatal(err, full.Load(), deltas.Load(), lastSize.Load())
	}
	t.Logf("one change, one session and span removed among %d: %d request bytes", count, lastSize.Load())
	d.syncGraph()
	if len(d.graph.Sessions) != count-1 || d.graph.Sessions["a/task1"].Count != 2 {
		t.Fatal("wrong projection")
	}
	d.lib.items["a/task1"].meta.Count = 3
	drop.Store(true)
	if err = report(3); err == nil || lease.Load() != 2 {
		t.Fatal("unacknowledged change advanced local lease")
	}
	d.lib.items["a/task1"].meta.Count = 4
	if err = report(4); err != nil || full.Load() != 2 {
		t.Fatal("did not repair lost ack", err, full.Load())
	}
	reset()
	if err = report(5); err != nil || full.Load() != 3 || lease.Load() != 5 {
		t.Fatal("failed to rebase on empty replica", err)
	}
	d.syncGraph()
	if d.failed || len(d.graph.Sessions) != count-1 || d.graph.Sessions["a/task1"].Count != 4 {
		t.Fatal("latest state lost")
	}
}

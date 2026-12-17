package daemon

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"github.com/jobop/bard/internal/server"
)

type measuredReply struct {
	http.ResponseWriter
	size     *atomic.Int64
	truncate bool
}

func (w measuredReply) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w measuredReply) Write(b []byte) (int, error) {
	if w.truncate {
		if len(b) > 16 && w.size.Load() == 0 {
			n, err := w.ResponseWriter.Write(b[:len(b)-16])
			w.size.Store(int64(n))
			if err != nil {
				return n, err
			}
		}
		return len(b), nil
	}
	w.size.Add(int64(len(b)))
	return w.ResponseWriter.Write(b)
}

func TestLargeDirectorySync(t *testing.T) {
	s, err := server.New(api.Config{Auth: api.Auth{Mode: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	var size atomic.Int64
	var truncate atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/topology" || r.URL.Path == "/topology/related" {
			size.Store(0)
			w = measuredReply{w, &size, truncate.Load()}
		}
		s.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "node0", Namespace: "demo", SubscriptionMode: "full", Server: strings.TrimPrefix(srv.URL, "http://")}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Race instrumentation can dominate the HTTP deadline on shared CI hosts.
	// This test checks snapshot integrity, not wall-clock throughput.
	d.control.Timeout = time.Minute
	defer d.Close()
	path := t.TempDir() + "/graph"
	if err = d.RecoverTopology(path); err != nil {
		t.Fatal(err)
	}
	meta := api.Metadata{}
	for i := range 7 {
		meta[fmt.Sprintf("key%d", i)] = strings.Repeat("x", 250)
	}
	m := api.Meta{Harness: "pi", Provider: "pi", Description: strings.Repeat("s", 240), Metadata: meta, Version: api.Digest([]byte("test")), Count: 1, StartedAt: time.Now().Unix()}
	publish := func(i, count int) {
		c := cfg
		c.Node = fmt.Sprintf("node%d", i)
		cl := identity.ClientFor(c, nil, "registry")
		defer cl.CloseIdleConnections()
		reg := api.Registration{Address: "localhost:9999", Sessions: map[string]api.Meta{}}
		for j := range count {
			reg.Sessions[fmt.Sprintf("%s/s%d", c.Node, j)] = m
		}
		var ok bool
		if err := api.Call(cl, srv.URL+"/register", reg, &ok); err != nil || !ok {
			t.Fatal(err)
		}
	}
	// Instrumented builds can take longer than a lease. Keep publishers
	// online while the consumer is decoding and checkpointing the view.
	var online atomic.Int32
	stop, done := make(chan struct{}), make(chan struct{})
	defer func() { close(stop); <-done }()
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				for i := range online.Load() {
					c := cfg
					c.Node = fmt.Sprintf("node%d", i)
					cl := identity.ClientFor(c, nil, "registry")
					var ok bool
					err := api.Call(cl, srv.URL+"/renew", nil, &ok)
					cl.CloseIdleConnections()
					if err != nil || !ok {
						t.Errorf("lease for %s: %v", c.Node, err)
						return
					}
				}
			}
		}
	}()
	nodes := 42
	if os.Getenv("BARD_LARGE_DIRECTORY") == "1" {
		nodes = 620
	}
	for i := range nodes {
		publish(i, 100)
		online.Add(1)
	}
	localCfg := cfg
	localCfg.SubscriptionMode = ""
	local, err := New(localCfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if err = local.RecoverTopology(t.TempDir() + "/view"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	local.syncGraph()
	var total int
	if local.failed || !local.indexed {
		t.Fatal("no scoped directory")
	}
	if err = local.index.db.QueryRow("SELECT COUNT(*) FROM records WHERE kind='s'").Scan(&total); err != nil || total != 100 || size.Load() > 300000 {
		t.Fatal(err, total, size.Load())
	}
	t.Logf("related: namespace=%d sessions=%d bytes=%d sync=%s", nodes*100, total, size.Load(), time.Since(start))
	prev := local.remoteVersion
	publish(41, 99)
	start = time.Now()
	local.syncGraph()
	if local.failed || prev == "" || local.remoteVersion != prev || size.Load() > 1024 {
		t.Fatal("unrelated change triggered transfer", size.Load())
	}
	t.Logf("unrelated update: bytes=%d probe=%s", size.Load(), time.Since(start))
	one, err := local.lookupRemote("node41/s98", true)
	if err != nil || len(one.Sessions) != 1 || !one.Sessions["node41/s98"].Readable {
		t.Fatal("point query", err, one)
	}
	if _, ok, err := local.lookupSession("node41/s98"); err != nil || ok {
		t.Fatal("point query expanded subscription", err)
	}
	publish(41, 100)
	if nodes > 42 {
		folder := t.TempDir()
		run := func() {
			child := exec.Command(os.Args[0], "-test.run=^TestDirectoryConsumer$", "-test.v")
			child.Env = append(os.Environ(), "BARD_BENCH_SERVER="+cfg.Server, "BARD_BENCH_DIR="+folder)
			if result, err := child.CombinedOutput(); err != nil {
				t.Fatal(err, string(result))
			} else {
				t.Log(string(result))
			}
		}
		run()
		if size.Load() < 128<<20 {
			t.Fatal("not large enough", size.Load())
		}
		t.Log("large full bytes", size.Load())
		publish(41, 99)
		run()
		t.Log("change after restart bytes", size.Load())
		if size.Load() > 1<<20 {
			t.Fatal("full transfer after restart")
		}
		return
	}
	count := func(x *Daemon) int {
		var total int
		if err := x.index.db.QueryRow("SELECT COUNT(*) FROM records WHERE kind='s'").Scan(&total); err != nil {
			t.Fatal(err)
		}
		return total
	}
	check := func(want int, stale bool) {
		t.Helper()
		d.syncGraph()
		g, err := d.topology()
		if err != nil || g.Stale != stale || count(d) != want || len(g.Sessions) != 0 {
			t.Fatal(err, g.Stale, count(d), want)
		}
	}
	check(4200, false)
	full := size.Load()
	if full < 9<<20 || d.index.manifest == nil || len(d.pages) > 0 {
		t.Fatal(full, len(d.pages))
	}
	copy, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	if err = copy.RecoverTopology(path); err != nil || !copy.indexed || count(copy) != 4200 {
		t.Fatal("restart", err)
	}
	check(4200, false)
	if size.Load() > 1024 {
		t.Fatal("expensive conditional reply")
	}
	publish(41, 99)
	check(4199, false)
	delta := size.Load()
	if _, ok, e := d.lookupSession("node41/s99"); ok || e != nil || delta >= full/2 {
		t.Fatal("deletion or page reuse failed", delta, full)
	}
	t.Logf("full %d bytes, delete one session %d bytes", full, delta)
	publish(41, 101)
	truncate.Store(true)
	check(4199, true)
	truncate.Store(false)
	check(4201, false)
	if size.Load() >= full/2 {
		t.Fatal("lost committed manifest after interruption")
	}
	if _, ok, e := d.lookupSession("node41/s100"); !ok || e != nil {
		t.Fatal("missing recovered update", e)
	}
}

func TestRegistrationPagesAndLeaseIsolation(t *testing.T) {
	s, err := server.New(api.Config{Auth: api.Auth{Mode: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	var reject atomic.Bool
	var renewals atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/register") && reject.Load() {
			http.Error(w, "invalid registration", 400)
			return
		}
		if r.URL.Path == "/renew" && r.URL.Query().Get("stamp") == "1" {
			renewals.Add(1)
		}
		s.ServeHTTP(w, r)
	}))
	defer srv.Close()
	d, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Node: "a", Namespace: "demo", Server: strings.TrimPrefix(srv.URL, "http://")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	readers := []string{}
	for i := range 400 {
		readers = append(readers, fmt.Sprintf("agent-team-prod-%04d", i))
	}
	m := api.Meta{Harness: "pi", Provider: "pi", Version: api.Digest([]byte("test")), Count: 1, Readers: readers}
	for j := range 128 {
		d.lib.items[fmt.Sprintf("a/s%d", j)] = &snapshot{meta: m}
	}
	var lease atomic.Int64
	reg := api.Registration{Address: "localhost:9999", Stamp: 1}
	if err = d.register(&lease, &reg); err != nil {
		t.Fatal(err)
	}
	reject.Store(true)
	reg.Stamp = 2
	if err = d.register(&lease, &reg); err == nil {
		t.Fatal("expected rejection")
	}
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	close(ticks)
	d.keepLease(&lease, ticks)
	d.syncGraph()
	if lease.Load() != 1 || renewals.Load() != 1 || len(d.graph.Sessions) != 128 {
		t.Fatal(lease.Load(), renewals.Load(), len(d.graph.Sessions))
	}
	reject.Store(false)
	if err = d.register(&lease, &reg); err != nil || lease.Load() != 2 {
		t.Fatal(err)
	}
}

// Run the receiver in a separate process so publisher allocations do not
// contribute to the daemon heap measurement.
func TestDirectoryConsumer(t *testing.T) {
	endpoint := os.Getenv("BARD_BENCH_SERVER")
	if endpoint == "" {
		t.Skip("started by TestLargeDirectorySync")
	}

	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "node0", Namespace: "demo", SubscriptionMode: "full", Server: endpoint}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	path := os.Getenv("BARD_BENCH_DIR") + "/directory"
	if err = d.RecoverTopology(path); err != nil {
		t.Fatal(err)
	}
	want := 62000
	if d.indexed {
		want--
		if _, ok, e := d.lookupSession("node41/s99"); !ok || e != nil {
			t.Fatal(ok, e)
		}
	}
	var peak atomic.Uint64
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				metrics.Read(samples)
				peak.Store(max(peak.Load(), samples[0].Value.Uint64()))
			}
		}
	}()
	start := time.Now()
	d.syncGraph()
	var count int
	if !d.indexed || d.failed {
		t.Fatal("no indexed directory")
	}
	if err = d.index.db.QueryRow("SELECT count(*) FROM records WHERE kind='s'").Scan(&count); err != nil || count != want {
		t.Fatal(count, err)
	}
	if _, ok, e := d.lookupSession("node41/s99"); ok != (want == 62000) || e != nil {
		t.Fatal(ok, e)
	}
	if _, ok, e := d.lookupSession("node619/s99"); !ok || e != nil {
		t.Fatal(ok, e)
	}
	if _, e := d.current(api.Query{Current: "node0/s42"}); e != nil {
		t.Fatal(e)
	}
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	t.Logf("sessions=%d sync=%s sampled peak heap=%d live=%d", count, time.Since(start), peak.Load(), mem.HeapAlloc)
	if peak.Load() >= 128<<20 {
		t.Fatal("high heap usage")
	}
	v, e := d.directoryRead()
	if e != nil {
		t.Fatal(e)
	}
	defer v.tx.Rollback()
	if e = v.export(io.Discard); e != nil {
		t.Fatal(e)
	}
	if raw, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				t.Log("receiver including export", line)
			}
		}
	}
}

func TestSubscriptionSwitchAndKnownID(t *testing.T) {
	s, err := server.New(api.Config{Auth: api.Auth{Mode: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Node: "a", Namespace: "demo", Server: strings.TrimPrefix(srv.URL, "http://"), CacheDir: t.TempDir() + "/cache"}
	if _, err := New(api.Config{SubscriptionMode: "typo"}, nil); err == nil {
		t.Fatal("invalid subscription mode accepted")
	}
	data := []byte("evidence")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != api.Files+"b/work" {
			t.Error(r.URL.Path)
		}
		api.SendFile(w, r, api.Meta{Version: api.Digest(data)}, data)
	}))
	defer source.Close()
	publish := func(name string, hasSession bool) {
		c := cfg
		c.Node = name
		client := identity.ClientFor(c, nil, "registry")
		defer client.CloseIdleConnections()
		reg := api.Registration{Address: strings.TrimPrefix(source.URL, "http://"), Sessions: map[string]api.Meta{}}
		if hasSession {
			reg.Sessions[name+"/work"] = api.Meta{Provider: "pi", Harness: "pi", Count: 1, Version: api.Digest(data), Size: len(data)}
		}
		var ok bool
		if err := api.Call(client, srv.URL+"/register", reg, &ok); err != nil || !ok {
			t.Fatal(err)
		}
	}
	publish("a", true)
	publish("b", true)
	path := t.TempDir() + "/view"
	open := func(mode string, recover bool) *Daemon {
		cfg.SubscriptionMode = mode
		d, err := New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.RecoverTopology(path); err != nil || d.indexed != recover {
			t.Fatal("wrong checkpoint", mode, err, d.indexed)
		}
		d.syncGraph()
		if d.failed || !d.indexed {
			t.Fatal("sync failed", mode)
		}
		return d
	}
	full := open("full", false)
	if _, ok, err := full.lookupSession("b/work"); err != nil || !ok {
		t.Fatal(err)
	}
	full.Close()
	local := open("", false)
	f, err := local.fetch(api.Query{Session: "b/work"})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(f.Path); err != nil || string(b) != string(data) {
		t.Fatal(err)
	}
	if _, ok, err := local.lookupSession("b/work"); err != nil || ok {
		t.Fatal("fetch expanded subscription", err)
	}
	local.Close()
	local = open("related", true)
	defer local.Close()
	publish("a", false)
	local.syncGraph()
	if _, ok, err := local.lookupSession("a/work"); err != nil || ok || local.failed {
		t.Fatal("removed publication survived", err)
	}
}

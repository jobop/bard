package daemon

import (
	"github.com/jobop/bard/internal/api"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestArchiveFailureCannotBypassRevocation(t *testing.T) {
	var fallback atomic.Int32
	var code atomic.Int32
	item := cacheSample("evidence")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallback.Add(1)
		if r.URL.Query().Get("version") != item.meta.Version {
			t.Error("unversioned fallback")
		}
		api.SendFile(w, r, item.meta, item.data)
	}))
	defer source.Close()
	archive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", int(code.Load()))
	}))
	defer archive.Close()
	address := strings.TrimPrefix(archive.URL, "http://")
	d := testCache(t, api.Config{Archive: address})
	m := item.meta
	m.Address, m.LiveAddress, m.Retrieval, m.Readable = address, strings.TrimPrefix(source.URL, "http://"), "http", true
	m.ExpiresAt = time.Now().Unix() + 60
	q := api.Query{Session: "remote/s", Version: m.Version}
	d.graph.Sessions = map[string]api.Meta{q.Session: m}
	code.Store(503)
	f, err := d.fetch(q)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int32{401, 403, 409, 410} {
		code.Store(status)
		if _, err := d.fetch(q); err == nil {
			t.Fatal("unexpected fallback", status)
		}
	}
	if fallback.Load() != 1 {
		t.Fatal(fallback.Load())
	}
	if err := d.expireCache(time.Unix(m.ExpiresAt, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal("expired file remained")
	}
}

func TestOfflineSessionExpiryPrunesEdges(t *testing.T) {
	now := time.Now().Unix()
	d := &Daemon{failed: true, fetched: time.Now(), graph: api.Graph{
		Sessions: map[string]api.Meta{"a/s": {ExpiresAt: now}, "b/s": {ExpiresAt: now + 100}},
		Calls:    map[string]api.Invocation{"c": {Caller: "a/s", Callee: "b/s", Prior: []string{"a/s"}, Sources: []string{"a/s"}, ExpiresAt: now + 10}},
	}}
	g, err := d.topology()
	c := g.Calls["c"]
	if err != nil || !g.Stale || len(g.Sessions) != 1 || c.Caller != "" || len(c.Prior)+len(c.Sources) != 0 || c.Callee != "b/s" {
		t.Fatal(err, g)
	}
}

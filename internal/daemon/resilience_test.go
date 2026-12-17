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
	var code atomic.Int32
	item := cacheSample("evidence")
	archive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code.Load() == 200 {
			api.SendFile(w, r, item.meta, item.data)
			return
		}
		http.Error(w, "unavailable", int(code.Load()))
	}))
	defer archive.Close()
	address := strings.TrimPrefix(archive.URL, "http://")
	d := testCache(t, api.Config{StoreAddress: address})
	m := item.meta
	m.Address, m.Retrieval, m.Readable = address, "http", true
	m.ExpiresAt = time.Now().Unix() + 60
	d.lib.items["node/s"] = item
	q := api.Query{Session: "node/s", Version: m.Version}
	d.graph.Sessions = map[string]api.Meta{q.Session: m}
	code.Store(200)
	f, err := d.fetch(q)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int32{401, 403, 404, 409, 410, 503} {
		code.Store(status)
		if _, err := d.fetch(q); err == nil {
			t.Fatal("unexpected fallback", status)
		}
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

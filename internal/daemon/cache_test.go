package daemon

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"context"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
)

func testCache(t *testing.T, c api.Config) *Daemon {
	t.Helper()
	c.Node, c.Namespace, c.CacheDir = "node", "test", t.TempDir()
	if err := os.Chmod(c.CacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	d, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func cacheSample(s string) *snapshot {
	data := []byte(s)
	return &snapshot{meta: api.Meta{Count: 1, Harness: "pi", Provider: "pi", Version: api.Digest(data), Size: len(data)}, data: data}
}
func TestCacheQuotaAtConcurrentCommit(t *testing.T) {
	for _, limits := range []api.Config{{CacheMaxBytes: 64}, {CacheMaxFiles: 8}, {CacheMaxFiles: 8, CacheMaxBytes: 65}} {
		d := testCache(t, limits)
		var success atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 128; i++ {
			seedStore(t, d, fmt.Sprintf("node/s%d", i), "abcdefgh")
		}
		for id := range d.graph.Sessions {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := d.fetch(api.Query{Session: id})
				if err == nil {
					success.Add(1)
				} else if !strings.Contains(err.Error(), "quota exceeded") {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		files, err := os.ReadDir(d.lib.cfg.CacheDir)
		if err != nil || len(files) != 8 || success.Load() != 8 {
			t.Fatal(limits, err, len(files), success.Load())
		}
	}
}
func TestCacheQuotaReplacement(t *testing.T) {
	d := testCache(t, api.Config{CacheMaxBytes: 4, CacheMaxFiles: 1})
	q := api.Query{Session: "node/s"}
	seedStore(t, d, q.Session, "old")
	first, err := d.fetch(q)
	if err != nil {
		t.Fatal(err)
	}
	seedStore(t, d, q.Session, "large")
	if _, err = d.fetch(q); err == nil {
		t.Fatal("oversized replacement")
	}
	if data, err := os.ReadFile(first.Path); err != nil || string(data) != "old" {
		t.Fatal("lost previous entry")
	}
	seedStore(t, d, q.Session, "next")
	if f, err := d.fetch(q); err != nil || f.Path != first.Path || f.Cached {
		t.Fatal(f, err)
	}
}
func TestCacheRetentionNamespace(t *testing.T) {
	d := testCache(t, api.Config{})
	dir := d.lib.cfg.CacheDir
	q := api.Query{Session: "node/s"}
	seedStore(t, d, q.Session, "work")
	f, err := d.fetch(q)
	if err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-24 * time.Hour)
	setOld := func(path string) {
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
	}
	setOld(f.Path)
	for _, name := range []string{"other.snapshot", "source.jsonl", ".fetch-active"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
			t.Fatal(err)
		}
		setOld(path)
	}
	if err := os.Symlink(f.Path, filepath.Join(dir, strings.Repeat("c", 64)+".snapshot")); err != nil {
		t.Fatal(err)
	}
	sweep := func(want int) {
		t.Helper()
		if err := d.expireCache(time.Now()); err != nil {
			t.Fatal(err)
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != want {
			t.Fatal(err, files)
		}
	}
	sweep(5)
	// This test drives sweeps explicitly. Avoid an implicit sweep on a second boundary.
	d.cacheSweep.Store(time.Now().Unix() + 60)
	d.lib.cfg.CacheIdleSeconds = 120
	if f, err := d.fetch(q); err != nil || !f.Cached {
		t.Fatal(err, f)
	}
	sweep(5)
	setOld(f.Path)
	d.fetchLocks[5].Lock()
	sweep(5)
	d.fetchLocks[5].Unlock()
	sweep(4)
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if f, err := d.fetch(q); err != nil || f.Cached {
		t.Fatal(err, f)
	}
}
func TestLargeCacheVersionsRevalidateAccess(t *testing.T) {
	var permit atomic.Bool
	permit.Store(true)
	var bytesSent atomic.Int64
	fixtures := map[string]*snapshot{}
	for i := 0; i < 5; i++ {
		fixtures[fmt.Sprintf("remote/s%d", i)] = cacheSample(strings.Repeat(string(rune('a'+i)), 1<<20))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !permit.Load() {
			http.Error(w, "withdrawn", 403)
			return
		}
		item := fixtures[strings.TrimPrefix(r.URL.Path, api.Files)]
		if item == nil {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("If-None-Match") == "" {
			bytesSent.Add(int64(len(item.data)))
		}
		api.SendFile(w, r, item.meta, item.data)
	}))
	defer srv.Close()
	d := testCache(t, api.Config{})
	d.graph.Sessions = map[string]api.Meta{}
	for id, item := range fixtures {
		m := item.meta
		m.Address, m.Retrieval, m.Readable = strings.TrimPrefix(srv.URL, "http://"), "http", true
		d.lib.cfg.StoreAddress = m.Address
		d.graph.Sessions[id] = m
	}
	for id, m := range d.graph.Sessions {
		for i, v := range []string{m.Version, "", m.Version, ""} {
			f, err := d.fetch(api.Query{Session: id, Version: v})
			if err != nil || f.Cached != (i > 0) {
				t.Fatal(i, f, err)
			}
			if data, err := os.ReadFile(f.Path); err != nil || !bytes.Equal(data, fixtures[id].data) {
				t.Fatal(err)
			}
		}
	}
	if bytesSent.Load() != 5<<20 {
		t.Fatal(bytesSent.Load())
	}
	permit.Store(false)
	for id, m := range d.graph.Sessions {
		for _, v := range []string{"", m.Version} {
			if _, err := d.fetch(api.Query{Session: id, Version: v}); err == nil {
				t.Fatal("stale permission")
			}
		}
	}
}

func TestCacheLeavesDirectoryPermissionsUnchanged(t *testing.T) {
	d := testCache(t, api.Config{CacheMaxFiles: 1, CacheIdleSeconds: 10})
	dir := d.lib.cfg.CacheDir
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkDir := func() {
		t.Helper()
		info, err := os.Stat(dir)
		if err != nil || !os.SameFile(info, before) || info.Mode() != before.Mode() {
			t.Fatal("cache directory or permissions changed", info, err)
		}
		if _, err := os.ReadDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	q := api.Query{Session: "node/a"}
	seedStore(t, d, q.Session, "first")
	f, err := d.fetch(q)
	if err != nil {
		t.Fatal(err)
	}
	checkDir()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	checkDir()
	restarted, err := New(d.lib.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	checkDir()
	seedStore(t, restarted, q.Session, "first")
	got, err := restarted.fetch(q)
	if err != nil || !got.Cached || got.Path != f.Path {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(got.Path); err != nil || string(data) != "first" {
		t.Fatal(err)
	}
	seedStore(t, restarted, "node/b", "second")
	if _, err := restarted.fetch(api.Query{Session: "node/b"}); err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatal("quota lost", err)
	}
	if err := restarted.expireCache(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal("stale snapshot", err)
	}
	if _, err := restarted.fetch(api.Query{Session: "node/b"}); err != nil {
		t.Fatal(err)
	}
	checkDir()
}

// Even same-publisher cache tests must pass through a real Session Store.
func seedStore(t *testing.T, d *Daemon, id, text string) {
	t.Helper()
	if d.objects == nil {
		store, err := archive.Open(api.Storage{Type: "memory"})
		if err != nil {
			t.Fatal(err)
		}
		d.objects = &archive.Service{Auth: d.lib.cfg.Auth, Namespace: d.lib.cfg.Namespace, Store: store}
		d.lib.cfg.StoreAddress = "embedded"
		d.graph.Sessions = map[string]api.Meta{}
	}
	it := cacheSample(text)
	m := it.meta
	m.Format = "visible-json"
	if _, err := d.objects.Save(context.Background(), d.lib.cfg.Node, id, m, it.data); err != nil {
		t.Fatal(err)
	}
	m.Retrieval = "embedded"
	m.Address = "embedded"
	m.Readable = true
	d.graph.Sessions[id] = m
}

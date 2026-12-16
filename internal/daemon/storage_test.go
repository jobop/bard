package daemon

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestStorageConfig(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	httpStore := api.Storage{Type: "http", Endpoint: "localhost:8081"}
	bucket := api.Storage{Type: "s3", Endpoint: "s3.us-east-1.amazonaws.com", Bucket: "bard-test", Region: "us-east-1"}
	for _, bad := range []api.Config{
		{Archive: "localhost:8081", Storage: httpStore},
		{Archive: "localhost:8081", Storage: bucket},
		{Storage: api.Storage{Type: "http", Endpoint: "https://untrusted:123"}},
		{Storage: api.Storage{Type: "http", Endpoint: "localhost:123", Bucket: "test"}},
		{Storage: api.Storage{Type: "memory"}},
		{Storage: api.Storage{Type: "s3", Endpoint: "example.com:9000", Bucket: "test", Insecure: true}},
		{Storage: api.Storage{Type: "s3", Endpoint: "example.com"}},
	} {
		if _, err := configureStorage(&bad); err == nil {
			t.Fatalf("accepted invalid config: %+v", bad.Storage)
		}
	}
	c := api.Config{Storage: httpStore}
	if obj, err := configureStorage(&c); err != nil || obj != nil || c.Archive != httpStore.Endpoint {
		t.Fatal(c, err)
	}
	first := api.Config{Storage: bucket}
	if obj, err := configureStorage(&first); err != nil || obj == nil || !strings.HasPrefix(first.Archive, "s3:") || strings.Contains(first.Archive, bucket.Bucket) {
		t.Fatal(first.Archive, err)
	}
	other := api.Config{Storage: bucket}
	other.Storage.Bucket = "other-bucket"
	if _, err := configureStorage(&other); err != nil || other.Archive == first.Archive {
		t.Fatal("different buckets share a binding", err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	if _, err := New(api.Config{Storage: bucket}, nil); err == nil {
		t.Fatal("missing credentials")
	}
}

func TestDirectS3Fallback(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	var status, requests, fallback atomic.Int32
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/bard-test/bard/none/v1/test/remote/s.json" || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Errorf("bad S3 request: %s", r.URL.Path)
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer s3.Close()
	d := testCache(t, api.Config{Storage: api.Storage{Type: "s3", Endpoint: strings.TrimPrefix(s3.URL, "http://"), Insecure: true, Bucket: "bard-test", Region: "us-east-1"}})
	defer d.Close()
	item := cacheSample("payload")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallback.Add(1)
		if r.URL.Query().Get("version") != item.meta.Version {
			t.Error("missing version")
		}
		w.Header().Set("ETag", strconv.Quote(item.meta.Version))
		w.Write(item.data)
	}))
	defer source.Close()
	q := api.Query{Session: "remote/s"}
	m := item.meta
	m.Readable, m.Retrieval, m.Address, m.LiveAddress = true, "s3", "s3:"+api.Digest(nil), strings.TrimPrefix(source.URL, "http://")
	d.graph.Sessions = map[string]api.Meta{q.Session: m}
	d.fetched = time.Now()
	if _, err := d.fetch(q); err == nil || requests.Load() != 0 {
		t.Fatal("accepted a different bucket", err)
	}
	m.Address = d.lib.cfg.Archive
	d.graph.Sessions[q.Session] = m
	status.Store(http.StatusNotFound)
	f, err := d.fetch(q)
	if err != nil || fallback.Load() != 1 {
		t.Fatal(f, err, fallback.Load())
	}
	if b, err := os.ReadFile(f.Path); err != nil || !bytes.Equal(b, item.data) {
		t.Fatal(err)
	}
	status.Store(http.StatusForbidden)
	if _, err := d.fetch(q); err == nil || fallback.Load() != 1 || requests.Load() != 2 {
		t.Fatal("reused denied data or fell back on 403", err, requests.Load(), fallback.Load())
	}
	if _, err := d.readObject(context.Background(), q.Session, m.Version, false, time.Second); err == nil {
		t.Fatal("denied object read")
	}
}

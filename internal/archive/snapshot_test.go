package archive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestS3PolicyOnCacheHit(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	now := time.Now().Unix()
	raw := []byte("record")
	meta := api.Meta{Version: api.Digest(raw), Size: len(raw), Readers: []string{"bob"}, Count: 1, Provider: "pi", Format: "native-jsonl", ExpiresAt: now + 3600}
	const id = "alice/one"
	blob, _ := json.Marshal(stored{Publication: api.Publication{Session: id, Meta: meta}, Data: raw})
	var current atomic.Value
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bard-test/bard/v1/demo/alice/one.json" {
			t.Error(r.URL.Path)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(blob)))
		w.Header().Set("ETag", strconv.Quote("object-etag"))
		w.Header().Set("Last-Modified", time.Unix(now, 0).UTC().Format(http.TimeFormat))
		if r.Method == "HEAD" {
			w.Header().Set("X-Amz-Meta-Bard-Policy", current.Load().(string))
			return
		}
		gets.Add(1)
		w.Write(blob)
	}))
	defer srv.Close()
	store, err := Open(api.Storage{Type: "s3", Region: "us-east-1", Insecure: true, Endpoint: strings.TrimPrefix(srv.URL, "http://"), Bucket: "bard-test"})
	if err != nil {
		t.Fatal(err)
	}
	s := Service{Auth: api.Auth{Mode: "bearer"}, Namespace: "demo", Store: store}
	check := func(p readPolicy, want int) {
		t.Helper()
		b, _ := json.Marshal(p)
		current.Store(base64.RawURLEncoding.EncodeToString(b))
		data, err := s.Read(context.Background(), "bob", id, meta.Version, true)
		var e *api.HTTPError
		if data != nil || want == 0 && err != nil || want != 0 && (!errors.As(err, &e) || e.Status != want) {
			t.Fatal(want, err)
		}
	}
	check(readPolicy{meta.Version, now + 3600, meta.Readers}, 0)
	check(readPolicy{meta.Version, now + 3600, nil}, 403)
	check(readPolicy{meta.Version, now - 1, meta.Readers}, 410)
	check(readPolicy{api.Digest(nil), now + 3600, meta.Readers}, 409)
	if gets.Load() != 0 {
		t.Fatal("re-downloaded a cached object")
	}
	current.Store("")
	if _, err := s.Read(context.Background(), "bob", id, meta.Version, true); err != nil || gets.Load() != 1 {
		t.Fatal("legacy policy not checked", err)
	}
	data, err := s.Read(context.Background(), "bob", id, meta.Version, false)
	if err != nil || !bytes.Equal(data, raw) || gets.Load() != 2 {
		t.Fatal("full read-back failed", err)
	}
}

// HTTP archives and native S3 share the same object key layout.
func TestNamespaceIsolationInSharedStore(t *testing.T) {
	store, err := Open(api.Storage{Type: "memory"})
	if err != nil {
		t.Fatal(err)
	}
	const id = "alice/work"
	for _, auth := range []api.Auth{{Mode: "none"}, {Mode: "bearer"}} {
		for _, namespace := range []string{"default", "red", "blue"} {
			service := Service{Auth: auth, Namespace: namespace, Store: store}
			data := []byte(auth.Mode + "-" + namespace)
			m := api.Meta{Provider: "pi", Count: 1, Readers: []string{"bob"}, Format: "native-jsonl", Size: len(data), Version: api.Digest(data)}
			if _, err := service.Save(context.Background(), "alice", id, m, data); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, auth := range []api.Auth{{Mode: "none"}, {Mode: "bearer"}} {
		for _, namespace := range []string{"default", "red", "blue"} {
			service := Service{Auth: auth, Namespace: namespace, Store: store}
			want := auth.Mode + "-" + namespace
			got, err := service.Read(context.Background(), "bob", id, api.Digest([]byte(want)), false)
			if err != nil || string(got) != want {
				t.Fatal(want, string(got), err)
			}
		}
	}
}

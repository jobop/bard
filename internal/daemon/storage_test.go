package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestStorageAuthEndpoint(t *testing.T) {
	a := &api.StoreAuth{Mode: "bearer", StoreCredential: api.StoreCredential{TokenEnv: "STORE_TOKEN"}}
	for _, endpoint := range []string{"http://example.org", "https://token@example.org", "example.org:0", "example.org:99999", "example.org:123?a=b", "example.org#frag", "example.org/bucket", "https://host//", "https://[::1]:invalid"} {
		c := api.Config{Storage: api.Storage{Type: "http", Auth: a, Endpoint: endpoint}}
		if _, err := configureStorage(&c); err == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
	c := api.Config{Auth: api.Auth{Mode: "none"}, Storage: api.Storage{Type: "http", Auth: a, Endpoint: "https://example.org"}}
	if _, err := configureStorage(&c); err != nil || c.StoreAddress != "example.org:443" || c.StoreAuth().Scheme() != "https://" || c.Auth.Scheme() != "http://" {
		t.Fatalf("unexpected endpoint %s: %v", c.StoreAddress, err)
	}
}

func TestStorageConfig(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	httpStore := api.Storage{Type: "http", Endpoint: "localhost:8081"}
	bucket := api.Storage{Type: "s3", Endpoint: "s3.us-east-1.amazonaws.com", Bucket: "bard-test", Region: "us-east-1"}
	for _, bad := range []api.Config{
		{Storage: api.Storage{Type: "http", Endpoint: "https://untrusted:123/../path"}},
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
	if obj, err := configureStorage(&c); err != nil || obj != nil || c.StoreAddress != httpStore.Endpoint {
		t.Fatal(c, err)
	}
	first := api.Config{Storage: bucket}
	if obj, err := configureStorage(&first); err != nil || obj == nil || !strings.HasPrefix(first.StoreAddress, "s3:") || strings.Contains(first.StoreAddress, bucket.Bucket) {
		t.Fatal(first.StoreAddress, err)
	}
	other := api.Config{Storage: bucket}
	other.Storage.Bucket = "other-bucket"
	if _, err := configureStorage(&other); err != nil || other.StoreAddress == first.StoreAddress {
		t.Fatal("different buckets share a binding", err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	if _, err := New(api.Config{Storage: bucket}); err == nil {
		t.Fatal("missing credentials")
	}
}

func TestDirectS3NeverFallsBack(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	var status, requests atomic.Int32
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
	q := api.Query{Session: "remote/s"}
	m := item.meta
	m.Readable, m.Retrieval, m.Address = true, "s3", "s3:"+api.Digest(nil)
	d.graph.Sessions = map[string]api.Meta{q.Session: m}
	d.fetched = time.Now()
	if _, err := d.fetch(q); err == nil || requests.Load() != 0 {
		t.Fatal("accepted a different bucket", err)
	}
	m.Address = d.lib.cfg.StoreAddress
	d.graph.Sessions[q.Session] = m
	status.Store(http.StatusNotFound)
	if _, err := d.fetch(q); err == nil {
		t.Fatal("missing S3 object fell back")
	}
	status.Store(http.StatusForbidden)
	if _, err := d.fetch(q); err == nil || requests.Load() != 2 {
		t.Fatal("reused denied data or fell back on 403", err, requests.Load())
	}
	if _, err := d.readObject(context.Background(), q.Session, m.Version, false, time.Second); err == nil {
		t.Fatal("denied object read")
	}
}

func TestNoAuthGatewayOrigins(t *testing.T) {
	auth := api.Auth{Mode: "none"}
	for addr, expected := range map[string]string{
		"https://gateway.internal/bard/Store/": "https://gateway.internal:443/bard/Store",
		"http://gateway.internal/bard/v1":      "http://gateway.internal:80/bard/v1",
		"https://gateway.internal/":            "https://gateway.internal:443",
		"http://gateway.internal":              "http://gateway.internal:80",
		"https://[::1]:8443":                   "https://[::1]:8443",
		"localhost:8080":                       "http://localhost:8080",
	} {
		c := api.Config{Server: addr, Auth: auth, Storage: api.Storage{Type: "http", Endpoint: addr}}
		if err := ValidateServers(c); err != nil {
			t.Fatal(addr, err)
		}
		if _, err := configureStorage(&c); err != nil || c.StoreURL() != expected {
			t.Fatal(addr, c.StoreURL(), err)
		}
		if u := auth.RegistryURL(addr); u != strings.TrimSuffix(addr, "/") && u != expected {
			t.Fatal(u)
		}
	}
	for _, addr := range []string{"https://u:p@gateway", "https://gateway/a/../b", "https://gateway/a%2Fb", "https://gateway/a//b", "https://gateway:0", "https://gateway:90000", "http://gateway?x", "https://gateway#y", "ftp://gateway", "https://gateway//"} {
		c := api.Config{Server: addr, Auth: auth, Storage: api.Storage{Type: "http", Endpoint: addr}}
		if ValidateServers(c) == nil {
			t.Error("accepted invalid registry", addr)
		}
		if _, err := configureStorage(&c); err == nil {
			t.Error("accepted invalid Store", addr)
		}
	}
}

func TestDiscoveredHTTPStore(t *testing.T) {
	t.Setenv("LOCAL_STORE_KEY", "local-secret")
	var localCalls, remoteCalls atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localCalls.Add(1)
	}))
	defer local.Close()
	item := cacheSample("evidence")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Bard-Namespace") != "test" ||
			r.Header.Get("Bard-Node") != "node" || r.URL.Query().Get("version") != item.meta.Version {
			t.Error("unexpected headers or version")
		}
		if remoteCalls.Add(1) == 1 {
			api.SendFile(w, r, item.meta, item.data)
			return
		}
		http.Redirect(w, r, local.URL, http.StatusTemporaryRedirect)
	}))
	defer remote.Close()
	auth := &api.StoreAuth{Mode: "bearer", StoreCredential: api.StoreCredential{TokenEnv: "LOCAL_STORE_KEY"}}
	d := testCache(t, api.Config{Storage: api.Storage{Type: "http", Endpoint: local.URL, Auth: auth}})
	defer d.Close()
	m := item.meta
	m.Address, m.Retrieval, m.Readable = remote.URL+"/gateway", "http", true
	q := api.Query{Session: "remote/job"}
	d.graph.Sessions = map[string]api.Meta{q.Session: m}
	if _, err := d.fetch(q); err != nil {
		t.Fatal(err)
	}
	if _, err := d.fetch(q); err == nil || localCalls.Load() != 0 || remoteCalls.Load() != 2 {
		t.Fatal("redirect, fallback or cached body bypassed the remote Store")
	}
}

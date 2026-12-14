package server

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestUploadPolicy(t *testing.T) {
	c := api.Config{Nodes: map[string]string{"a": "demo"}, Archives: map[string]string{"demo": "localhost:1234"}, Catalog: t.TempDir() + "/catalog.json"}
	s, err := New(c)
	if err != nil || s.uploadLimit != 1<<20 {
		t.Fatal("unexpected default", err)
	}
	for _, bad := range []int{-1, 0, api.MaxFile + 1} {
		c.MaxSessionUploadBytes = &bad
		if _, e := New(c); e == nil {
			t.Fatal("accepted invalid limit", bad)
		}
	}
	limit := 128
	c.MaxSessionUploadBytes = &limit
	s, err = New(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.LoadCatalog(); err != nil {
		t.Fatal(err)
	}
	call := func(path string, payload any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(payload)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{DNSNames: []string{"a.demo.bard"}}}}}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	m := api.Meta{Size: 129, Count: 1, Provider: "pi", Format: "native-jsonl", Version: api.Digest(nil), Address: "localhost:1234"}
	// A larger file may still be discovered and fetched directly.
	call("/register", api.Registration{Address: m.Address, Sessions: map[string]api.Meta{"a/fix": m}}, 200)
	var g api.Graph
	if e := json.Unmarshal(call("/topology", nil, 200), &g); e != nil || g.MaxSessionUploadBytes != limit {
		t.Fatal(g, e)
	}
	var delta api.Graph
	if e := json.Unmarshal(call("/topology?since="+g.Version, nil, 200), &delta); e != nil || !delta.Unchanged || delta.MaxSessionUploadBytes != limit {
		t.Fatal(delta, e)
	}
	for _, size := range []int{0, 129, 128} {
		m.Size = size
		want := 413
		if size == limit {
			want = 200
		}
		call("/publish", api.Publication{Session: "a/fix", Meta: m}, want)
	}
}

package archive

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/jobop/bard/internal/api"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestArchivePolicy(t *testing.T) {
	store, e := Open(api.Storage{Type: "memory"})
	if e != nil {
		t.Fatal(e)
	}
	s := Service{Namespace: "demo", Store: store}
	raw := []byte("{\"role\":\"assistant\"}\n")
	m := api.Meta{Provider: "pi", Readers: []string{"bob"}, Count: 1, Version: api.Digest(raw), Format: "native-jsonl", Size: len(raw)}
	check := func(peer, method, etag string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, api.Files+"alice/fix", bytes.NewReader(raw))
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{DNSNames: []string{peer + ".bard"}}}}}
		header, _ := json.Marshal(m)
		r.Header.Set("Bard-Meta", string(header))
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%v %v: got %v want %v", peer, method, w.Code, status)
		}
		if method == "GET" && status == 200 && !bytes.Equal(w.Body.Bytes(), raw) {
			t.Fatal("changed bytes")
		}
	}
	tag := strconv.Quote(m.Version)
	check("bob.demo", "PUT", "", 403)
	check("alice.demo", "PUT", "", 200)
	check("bob.other", "GET", "", 403)
	check("bob.demo", "GET", "", 200)
	check("bob.demo", "GET", tag, 304)
	calls := 0
	s.Authorize = func(_ context.Context, in ReadRequest) (bool, error) {
		calls++
		if in.Namespace != "demo" || in.Reader != "bob" || in.Session != "alice/fix" || in.Version != m.Version {
			t.Fatal(in)
		}
		switch calls {
		case 1:
			return true, nil
		case 2:
			return false, nil
		default:
			return false, errors.New("unavailable")
		}
	}
	check("carol.demo", "GET", tag, 403)
	check("bob.other", "GET", tag, 403)
	check("bob.demo", "GET", tag, 304)
	check("bob.demo", "GET", tag, 403)
	check("bob.demo", "GET", tag, 503)
	if calls != 3 {
		t.Fatalf("unexpected policy calls %d", calls)
	}
	s.Authorize = nil
	m.Readers = nil
	check("alice.demo", "PUT", "", 200)
	check("bob.demo", "GET", tag, 403)
	m.Version = api.Digest(nil)
	check("alice.demo", "PUT", "", 400)
	check("alice.demo", "GET", "", 200)
	raw = []byte(`[{"role":"assistant","text":"test","index":0,"offset":0}]`)
	m.Format = ""
	m.Size = 0
	m.Version = api.Digest(raw)
	old, _ := json.Marshal(map[string]any{"session": "alice/fix", "meta": m, "records": json.RawMessage(raw)})
	if e := store.Put(context.Background(), key("demo", "alice/fix"), old, api.Meta{}); e != nil {
		t.Fatal(e)
	}
	check("alice.demo", "GET", "", 200)
}

package archive

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"github.com/jobop/bard/internal/api"
	"net/http/httptest"
	"testing"
)

func TestArchivePolicy(t *testing.T) {
	store, e := Open(api.Storage{Type: "memory"})
	if e != nil {
		t.Fatal(e)
	}
	s := Service{Topic: "demo", Store: store}
	check := func(peer, path string, v any, status int) {
		t.Helper()
		b, _ := json.Marshal(v)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{DNSNames: []string{peer + ".bard"}}}}}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%v %v: got %v want %v", peer, path, w.Code, status)
		}
	}
	rows := []api.Record{{Role: "assistant", Text: "test"}}
	doc := api.Snapshot{Session: "alice/fix", Records: rows, Meta: api.Meta{Count: 1, Provider: "pi", Readers: []string{"bob"}, Version: api.Hash(rows)}}
	q := api.Query{Session: doc.Session, Version: doc.Meta.Version, Size: 1}
	const put = "/v1/snapshots"
	const read = "/v1/read"
	check("bob.demo", put, doc, 403)
	check("alice.demo", put, doc, 200)
	check("alice.demo", put, doc, 200)
	check("bob.other", read, q, 403)
	check("bob.demo", read, q, 200)
	doc.Meta.Readers = nil
	check("alice.demo", put, doc, 200)
	check("bob.demo", read, q, 403)
	doc.Records[0].Text = "modified"
	check("alice.demo", put, doc, 400)
	check("alice.demo", read, q, 200)
}

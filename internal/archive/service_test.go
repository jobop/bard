package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestStoreUploadLimit(t *testing.T) {
	store, err := Open(api.Storage{Type: "memory"})
	if err != nil {
		t.Fatal(err)
	}
	s := Service{Namespace: "demo", Store: store}
	for _, tc := range []struct{ size, length, want int }{
		{api.MaxFile + 1, -1, 413}, // Excessive declared snapshot size.
		{1, api.MaxFile + 1, 413},  // Underreported body with Content-Length.
		{1, -1, 400},               // Chunked body must still match its metadata.
	} {
		body := strings.NewReader("xx")
		r := httptest.NewRequest("PUT", api.Files+"alice/raw", body)
		r.ContentLength = int64(tc.length)
		r.Header.Set("Bard-Node", "alice")
		r.Header.Set("Bard-Namespace", "demo")
		m := api.Meta{Harness: "pi", Count: 1, Version: api.Digest([]byte("x")), Format: "native-jsonl", Size: tc.size}
		raw, _ := json.Marshal(m)
		r.Header.Set("Bard-Meta", string(raw))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want || tc.want == 413 && (body.Len() != 2 || w.Header().Get("Bard-Max-Bytes") != strconv.Itoa(api.MaxFile)) {
			t.Fatalf("%+v: got %d, %v, unread bytes %d", tc, w.Code, w.Header(), body.Len())
		}
	}
}

func TestArchivePolicy(t *testing.T) {
	store, e := Open(api.Storage{Type: "memory"})
	if e != nil {
		t.Fatal(e)
	}
	s := Service{Auth: api.Auth{Mode: "bearer"}, Namespace: "demo", Store: store}
	raw := []byte("{\"role\":\"assistant\"}\n")
	m := api.Meta{Provider: "pi", Readers: []string{"bob"}, Count: 1, Version: api.Digest(raw), Format: "native-jsonl", Size: len(raw)}
	var base string
	check := func(peer, method, etag string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, api.Files+"alice/fix", bytes.NewReader(raw))
		s.Verify = func(*http.Request) string {
			name, ns, _ := strings.Cut(peer, ".")
			if ns != "demo" {
				return ""
			}
			return name
		}
		header, _ := json.Marshal(m)
		r.Header.Set("Bard-Meta", string(header))
		if method == "PUT" && base != "" {
			r.Header.Set("Bard-Base-Version", base)
			r.Header.Set("Bard-Base-Revision", "0")
		}
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if method == "PUT" && w.Code == 200 {
			base = m.Version
		}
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
	check("bob.other", "GET", "", 401)
	check("bob.demo", "GET", "", 200)
	// Conditional reads must enforce the same namespace and reader checks.
	check("carol.demo", "GET", tag, 403)
	check("bob.other", "GET", tag, 401)
	check("bob.demo", "GET", tag, 304)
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

package server

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestNamespaceWebVisibility(t *testing.T) {
	s, err := New(api.Config{Nodes: map[string]string{"a": "demo", "b": "demo", "z": "elsewhere"},
		TopologyFilters: []api.Plugin{{Name: "filter", Options: []byte(`{"node":"b","mode":"exclude","match":{"project":"excluded"}}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	s.nodes["demo/a"] = lease{until: time.Now().Add(time.Hour), Registration: api.Registration{Recovered: true, Address: "private:1234", Sessions: map[string]api.Meta{
		"a/private":  {Harness: "pi", Description: "secret", Metadata: api.Metadata{"project": "internal"}},
		"a/public":   {Harness: "pi", Readers: []string{"b"}, Description: "secret"},
		"a/excluded": {Harness: "pi", Readers: []string{"b"}, Metadata: api.Metadata{"project": "excluded"}},
	}}}
	s.nodes["elsewhere/z"] = lease{until: time.Now().Add(time.Hour), Registration: api.Registration{Sessions: map[string]api.Meta{"z/other": {Harness: "pi"}}}}
	get := func(h http.Handler, node, method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Bard-Node", "a")
		if node != "" {
			r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{DNSNames: []string{node + ".demo.bard"}}}}}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if get(s, "b", "GET", "/web/").Code == 200 {
		t.Fatal("web enabled by default")
	}
	web := s.WithWeb()
	if get(web, "", "GET", "/web/data").Code != 403 || get(web, "b", "POST", "/web/data").Code != 405 {
		t.Fatal("accepted unauthenticated or write request")
	}
	w := get(web, "b", "GET", "/web/data?node=a")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"namespace":"demo"`) || !strings.Contains(body, `"node":"b"`) || !strings.Contains(body, `"a/public"`) || !strings.Contains(body, `"readable":false`) || !strings.Contains(body, `"recovered":true`) {
		t.Fatal(body)
	}
	for _, word := range []string{"secret", "private:1234", "internal", "readers", "z/other", "a/excluded"} {
		if strings.Contains(body, word) {
			t.Fatal("unexpected field", word, body)
		}
	}
	for _, path := range []string{"/web/", "/web/app.js"} {
		if w := get(web, "b", "GET", path); w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, w.Code)
		}
	}
}

package server

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestMetadataRetentionAndViews(t *testing.T) {
	cfg := api.Config{Nodes: map[string]string{"a": "demo", "b": "demo", "c": "demo"}, Catalog: t.TempDir() + "/catalog.json", Archives: map[string]string{"demo": "localhost:1234"},
		TopologyFilters: []api.Plugin{
			{Name: "filter", Options: json.RawMessage(`{"node":"b","mode":"exclude","match":{"project":"other"}}`)},
			{Name: "set", Options: json.RawMessage(`{"node":"b","values":{"view":"b"}}`)},
		}}
	start := func() *Registry {
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.LoadCatalog(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	call := func(node, path string, in any) api.Graph {
		b, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{DNSNames: []string{node + ".demo.bard"}}}}}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var g api.Graph
		if strings.HasPrefix(path, "/topology") {
			if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
				t.Fatal(err)
			}
		}
		return g
	}
	register := func(n string, entries map[string]api.Meta) {
		call(n, "/register", api.Registration{Address: "localhost:2345", Sessions: entries})
	}
	m := api.Meta{Size: 1, Count: 1, Provider: "pi", Format: "native-jsonl", Version: api.Digest(nil), Address: "localhost:1234", Metadata: api.Metadata{"project": "x"}, Readers: []string{"b"}}
	other := m
	other.Metadata = api.Metadata{"project": "other"}
	register("a", map[string]api.Meta{"a/s": m, "a/other": other})
	register("b", nil)
	register("c", nil)
	call("a", "/publish", api.Publication{Session: "a/s", Meta: m})
	b := call("b", "/topology", nil)
	if b.Sessions["a/s"].LiveAddress != "localhost:2345" || len(b.Sessions) != 1 || b.Sessions["a/s"].Metadata["view"] != "b" || !call("b", "/topology?since="+b.Version, nil).Unchanged {
		t.Fatal(b)
	}
	denied := call("c", "/topology?since="+b.Version, nil)
	if denied.Sessions["a/s"].LiveAddress != "" || denied.Unchanged || len(denied.Sessions["a/s"].Metadata) > 0 || denied.Sessions["a/s"].Address != "" {
		t.Fatal(denied)
	}
	if original := call("a", "/topology", nil); len(original.Sessions) != 2 || len(original.Sessions["a/s"].Metadata) != 1 {
		t.Fatal("reader annotation escaped")
	}
	m.Metadata["project"] = "y"
	register("a", map[string]api.Meta{"a/s": m})
	live := call("b", "/topology?since="+b.Version, nil)
	if live.Unchanged || live.Sessions["a/s"].Metadata["project"] != "y" || live.Sessions["a/s"].Retrieval != "daemon" {
		t.Fatal("stale archive shadowed current metadata", live)
	}
	s = start()
	register("b", nil)
	a := call("b", "/topology", nil).Sessions["a/s"]
	if a.Retrieval != "http" || a.Metadata["project"] != "x" || a.Metadata["view"] != "b" {
		t.Fatal(a)
	}
}

package server

import (
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestArchiveBackendPolicy(t *testing.T) {
	reg := Registry{cfg: api.Config{Archives: map[string]string{"a": "s3", "b": "archive.test:123"}}}
	ref := "s3:" + api.Digest([]byte("storage"))
	for _, tc := range []struct {
		namespace, method, address string
		want                       bool
	}{
		{"a", "s3", ref, true},
		{"a", "http", ref, false},
		{"a", "s3", "s3://another-bucket", false},
		{"a", "s3", "s3:", false},
		{"b", "http", "archive.test:123", true},
		{"b", "", "archive.test:123", true},
		{"b", "s3", ref, false},
		{"b", "http", "other:123", false},
		{"c", "s3", ref, false},
	} {
		if reg.acceptsArchive(tc.namespace, api.Meta{Retrieval: tc.method, Address: tc.address}) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestPublisherStoreLocations(t *testing.T) {
	reg := Registry{}
	for _, address := range []string{"http://service:888", "https://gateway.example/a/Store", "one.internal:7401", "store:8000/path", "other:123", "[::1]:8081", "127.0.0.1:80"} {
		if !reg.acceptsArchive("test", api.Meta{Retrieval: "http", Address: address}) {
			t.Fatal(address)
		}
	}
	for _, address := range []string{"", "user:secret@store:123", "http://user:secret@service:888", "ftp://service:888", "store:8000/path/../other", "store:8000/path?x", "store:8000//path", "store:0", "store:65536", "store:34?token=x", "store\n:80", ":80", "[not-ip]:8081", "embedded"} {
		if reg.acceptsArchive("test", api.Meta{Retrieval: "http", Address: address}) {
			t.Fatal(address)
		}
	}
	if !reg.acceptsArchive("test", api.Meta{Retrieval: "s3", Address: "s3:" + api.Digest([]byte("location"))}) {
		t.Fatal("fingerprint rejected")
	}
	if reg.acceptsArchive("test", api.Meta{Retrieval: "embedded", Address: "embedded"}) {
		t.Fatal("remote embedded reference")
	}
	original := api.Meta{Retrieval: "http", Revision: 1, Version: api.Digest([]byte("one")), Address: "first:1"}
	alias := original
	alias.Address = "second:2"
	if publicationConflict(alias, original) {
		t.Fatal("HTTP alias rejected")
	}
	alias.Version = api.Digest([]byte("two"))
	if !publicationConflict(alias, original) {
		t.Fatal("same revision changed body")
	}
	alias.Revision++
	alias.Retrieval = "s3"
	if !publicationConflict(alias, original) {
		t.Fatal("live session switched storage protocol")
	}
}

func TestViewsPreservePublisherAddress(t *testing.T) {
	for _, pin := range []string{"", "one.internal:7401"} {
		reg := Registry{}
		if pin != "" {
			reg.cfg.Archives = map[string]string{"demo": pin}
		}
		entries := map[string]api.Meta{
			"alice/published": {Address: "one.internal:7401"},
			"alice/pending":   {},
		}
		rows := []liveInput{{owner: "alice", reg: api.Registration{Sessions: entries}}}
		view, _, err := reg.buildView("alice", "demo", "base", false, 1, rows, nil)
		if err != nil {
			t.Fatal(err)
		}
		var routes routingIndex
		reg.buildRoutes(&routes, "demo", 1, rows, nil)
		for id, meta := range entries {
			partial, ok := routes.liveMeta(id)
			if !ok || partial.Address != meta.Address || view.Sessions[id].Address != meta.Address {
				t.Fatalf("%s pin %q: full %q related %q", id, pin, view.Sessions[id].Address, partial.Address)
			}
		}
	}
}

func TestGatewayStoreAllowlist(t *testing.T) {
	reg, err := New(api.Config{Archives: map[string]string{"demo": "https://Gateway.example/bard/Store/"}})
	if err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]bool{
		"https://gateway.example:443/bard/Store": true,
		"http://gateway.example:443/bard/Store":  false,
		"gateway.example:443/bard/store":         false,
		"gateway.example:443":                    false,
		"gateway.example:443/bard/Store/other":   false,
	} {
		if reg.acceptsArchive("demo", api.Meta{Retrieval: "http", Address: address}) != want {
			t.Fatal(address)
		}
	}
}

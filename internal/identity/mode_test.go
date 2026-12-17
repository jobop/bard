package identity

import (
	"net/http/httptest"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestExplicitModeOnly(t *testing.T) {
	open := api.Auth{Mode: "none"}
	for _, cfg := range []api.Config{
		{}, {Auth: api.Auth{Mode: "mtls"}}, {Auth: api.Auth{Mode: "typo"}},
		{Auth: open, CA: "ca.pem"}, {Auth: open, Nodes: map[string]string{"a": "test"}},
		{Auth: open, Sessions: map[string]api.Spec{"a": {Readers: []string{"b"}}}},
		{Auth: open, AutoPublish: map[string]api.Source{"pi": {Readers: []string{"b"}}}},
	} {
		if _, err := Load(cfg); err == nil {
			t.Errorf("accepted %v", cfg)
		}
	}
	req := httptest.NewRequest("POST", "/register", nil)
	req.Header.Set("Bard-Node", "node")
	req.Header.Set("Bard-Namespace", "namespace")
	if n, namespace := PeerFor(api.Auth{}, req); n != "" || namespace != "" {
		t.Fatal("trusted plaintext labels in TLS mode")
	}
	if n, namespace := PeerFor(open, req); n != "node" || namespace != "namespace" {
		t.Fatal("missing routing labels")
	}
	req.Header.Set("Bard-Node", "a/b")
	if n, _ := PeerFor(open, req); n != "" {
		t.Fatal("accepted invalid node")
	}
}

func TestNamespaceHeaders(t *testing.T) {
	for _, headers := range [][]string{
		nil, {"Bard-Namespace", ""}, {"Bard-Namespace", "a/b"},
		{"Bard-Namespace", "red", "Bard-Namespace", "blue"},
		{"Bard-Namespace", "red", "Bard-Node", "a"},
	} {
		r := httptest.NewRequest("POST", "/register", nil)
		r.Header.Set("Bard-Node", "b")
		for i := 0; i < len(headers); i += 2 {
			r.Header.Add(headers[i], headers[i+1])
		}
		if n, _ := PeerFor(api.Auth{Mode: "none"}, r); n != "" {
			t.Fatal("ambiguous or missing namespace accepted", headers)
		}
	}
}

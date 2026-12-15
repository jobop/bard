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
	req.Header.Set("Bard-Topic", "topic")
	if n, topic := PeerFor(api.Auth{}, req); n != "" || topic != "" {
		t.Fatal("trusted plaintext labels in TLS mode")
	}
	if n, topic := PeerFor(open, req); n != "node" || topic != "topic" {
		t.Fatal("missing routing labels")
	}
	req.Header.Set("Bard-Node", "a/b")
	if n, _ := PeerFor(open, req); n != "" {
		t.Fatal("accepted invalid node")
	}
}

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

package archive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPPolicy(t *testing.T) {
	for _, endpoint := range []string{"http://example.org", "https://user:pass@example.org", "https://example.org/?token=1", "https://example.org/#fragment", "file:///tmp/path"} {
		if _, err := HTTPPolicy(endpoint); err == nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/allow" {
			w.WriteHeader(204)
			return
		}
		http.Redirect(w, r, "/allow", http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	check, err := HTTPPolicy(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := check(context.Background(), ReadRequest{}); ok || err == nil {
		t.Fatal("policy followed redirect")
	}
}

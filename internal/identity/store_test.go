package identity

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestStoreAuthValidation(t *testing.T) {
	t.Setenv("STORE_KEY", "test-value")
	t.Setenv("BAD_SECRET", "x\r\ny")
	for _, a := range []api.StoreAuth{
		{}, {Mode: "bearerr"}, {Mode: "mtls"},
		{Mode: "none", CA: "invalid"},
		{Mode: "bearer", StoreCredential: api.StoreCredential{TokenEnv: "BAD_SECRET"}},
		{Mode: "bearer", StoreCredential: api.StoreCredential{TokenEnv: "STORE_KEY", Username: "alice"}},
		{Mode: "basic", StoreCredential: api.StoreCredential{Username: "bad:name", PasswordEnv: "STORE_KEY"}},
		{Mode: "apiKey", Header: "Bard-Meta", StoreCredential: api.StoreCredential{ValueEnv: "STORE_KEY"}},
		{Mode: "bearer", StoreCredential: api.StoreCredential{TokenEnv: "BARD_UNDEFINED_TEST_VAR"}},
	} {
		if _, err := StoreClient(api.Config{Storage: api.Storage{Type: "http", Auth: &a}}, nil); err == nil {
			t.Fatalf("accepted invalid credentials %v", a)
		}
	}
	for _, header := range []string{"host", "content-Length", "Bard-Node", "AUTHORIZATION", "X-Secret\n", "Transfer-Encoding", "If-None-Match", "Proxy-Authorization", "Baggage"} {
		if _, err := credentialHeader("apiKey", header); err == nil {
			t.Errorf("accepted %q", header)
		}
	}
	if err := Validate(api.Config{Auth: api.Auth{Mode: "bearer"}}); err == nil {
		t.Fatal("accepted Store auth for registry")
	}
	if err := Validate(api.Config{SDKReaders: []string{"bob"}, Storage: api.Storage{Type: "http", Auth: &api.StoreAuth{Mode: "none"}}}); err == nil {
		t.Fatal("anonymous Store accepted reader ACL")
	}
}

func TestStoreCredentialDestination(t *testing.T) {
	var redirected bool
	dest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected = true }))
	defer dest.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "test-value" {
			t.Error("missing API key")
		}
		http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	tr := source.Client().Transport.(*http.Transport)
	cl := client(credentials{tr, source.Listener.Addr().String(), "X-API-Key", "test-value"})
	defer cl.CloseIdleConnections()
	resp, err := cl.Get(source.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if redirected || resp.StatusCode != 307 {
		t.Fatal("followed redirect")
	}
	if _, err := cl.Get(dest.URL); err == nil {
		t.Fatal("contacted unconfigured service")
	}
	if _, err := cl.Get("http://" + source.Listener.Addr().String()); err == nil {
		t.Fatal("accepted insecure HTTP")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13}
	if _, err := StoreClient(api.Config{Storage: api.Storage{Type: "http", Auth: &api.StoreAuth{Mode: "mtls"}}}, tlsConfig); err == nil {
		t.Fatal("accepted missing client certificate")
	}
}

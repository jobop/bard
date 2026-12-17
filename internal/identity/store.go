package identity

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

var envName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")
var fieldName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,126}$")
var visible = regexp.MustCompile("^[!-~]+$")

func credentialHeader(mode, header string) (string, error) {
	switch mode {
	case "bearer", "basic":
		if header != "" {
			return "", fmt.Errorf("header is only supported for apiKey")
		}
		return "Authorization", nil
	case "apiKey":
		if header == "" {
			header = "X-API-Key"
		}
		key := strings.ToLower(header)
		if !fieldName.MatchString(header) || strings.HasPrefix(key, "bard-") || strings.HasPrefix(key, "content-") ||
			strings.HasPrefix(key, "proxy-") || strings.HasPrefix(key, "if-") || strings.HasPrefix(key, "x-forwarded-") {
			return "", fmt.Errorf("invalid or reserved API key header")
		}
		switch key {
		case "host", "authorization", "cookie", "connection", "keep-alive", "upgrade", "te", "trailer", "transfer-encoding", "expect", "range", "accept-encoding", "forwarded", "user-agent", "traceparent", "tracestate", "baggage":
			return "", fmt.Errorf("reserved API key header")
		}
		return http.CanonicalHeaderKey(header), nil
	default:
		return "", fmt.Errorf("unsupported HTTP Store authentication mode")
	}
}

// Both endpoints use the same validation and wire encoding.
func credential(mode string, c api.StoreCredential) (string, error) {
	var name string
	var expected api.StoreCredential
	switch mode {
	case "bearer":
		name = c.TokenEnv
		expected.TokenEnv = name
	case "apiKey":
		name = c.ValueEnv
		expected.ValueEnv = name
	case "basic":
		if !visible.MatchString(c.Username) || strings.Contains(c.Username, ":") {
			return "", fmt.Errorf("invalid Basic username")
		}
		name = c.PasswordEnv
		expected.Username, expected.PasswordEnv = c.Username, name
	}
	if c != expected || !envName.MatchString(name) {
		return "", fmt.Errorf("invalid Store credential configuration")
	}
	secret := os.Getenv(name)
	if len(secret) == 0 || len(secret) > 8192 || strings.ContainsAny(secret, "\r\n") || mode != "basic" && !visible.MatchString(secret) {
		return "", fmt.Errorf("missing or invalid Store credential in %s", name)
	}
	switch mode {
	case "basic":
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+secret)), nil
	case "bearer":
		return "Bearer " + secret, nil
	default:
		return secret, nil
	}
}

type credentials struct {
	*http.Transport
	address, header, value string
}

func (c credentials) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != c.address || r.URL.User != nil || r.Host != "" && r.Host != c.address {
		return nil, fmt.Errorf("unexpected Store destination")
	}
	req := r.Clone(r.Context())
	req.Header.Set(c.header, c.value)
	return c.Transport.RoundTrip(req)
}

// StoreClient only receives the locally pinned address. The registry cannot
// supply a credential destination or cause a redirect to another authority.
func StoreClient(c api.Config, registry *tls.Config) (*http.Client, error) {
	a := c.Storage.Auth
	if a == nil {
		return ClientFor(c, registry, "archive."+c.Namespace), nil
	}
	switch a.Mode {
	case "none":
		if *a != (api.StoreAuth{Mode: "none"}) {
			return nil, fmt.Errorf("unexpected credentials for anonymous Store")
		}
		c.Auth = api.Auth{Mode: "none"}
		return ClientFor(c, nil, ""), nil
	case "mtls":
		if a.Header != "" || a.StoreCredential != (api.StoreCredential{}) {
			return nil, fmt.Errorf("unexpected credentials for mTLS")
		}
		t := registry
		if a.Cert != "" || a.Key != "" || a.CA != "" {
			cfg := api.Config{Cert: a.Cert, Key: a.Key, CA: a.CA}
			var err error
			t, err = Load(cfg)
			if err != nil {
				return nil, err
			}
		}
		if t == nil || len(t.Certificates) == 0 {
			return nil, fmt.Errorf("Store mTLS requires a client key, certificate and CA")
		}
		if err := CheckNamespace(t, c.Node, c.Namespace); err != nil {
			return nil, err
		}
		return Client(t, "archive."+c.Namespace), nil
	}
	if a.Cert != "" || a.Key != "" {
		return nil, fmt.Errorf("client certificates require Store mTLS")
	}
	header, err := credentialHeader(a.Mode, a.Header)
	if err != nil {
		return nil, err
	}
	value, err := credential(a.Mode, a.StoreCredential)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if a.CA != "" {
		pem, err := os.ReadFile(a.CA)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid Store CA")
		}
	}
	return client(credentials{&http.Transport{TLSClientConfig: cfg, IdleConnTimeout: 30 * time.Second}, c.StoreAddress, header, value}), nil
}

type StoreVerifier func(*http.Request) string

// StoreServer binds credentials to publishers in this Store's namespace.
// Client-supplied routing labels never establish an authenticated identity.
func StoreServer(c api.Config) (*tls.Config, StoreVerifier, error) {
	switch c.Auth.Mode {
	case "", "mtls", "none":
		t, err := Load(c)
		if err == nil && t != nil {
			err = CheckNamespace(t, "archive", c.Namespace)
		}
		return t, nil, err
	}
	header, err := credentialHeader(c.Auth.Mode, c.Auth.Header)
	if err != nil {
		return nil, nil, err
	}
	if len(c.Auth.Clients) == 0 || c.CA != "" || len(c.Nodes) > 0 {
		return nil, nil, fmt.Errorf("Store header authentication requires clients and server cert/key only")
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, nil, err
	}
	publishers := map[[32]byte]string{}
	for _, p := range c.Auth.Clients {
		if !api.Name.MatchString(p.Publisher) {
			return nil, nil, fmt.Errorf("invalid credential publisher")
		}
		value, err := credential(c.Auth.Mode, p.StoreCredential)
		if err != nil {
			return nil, nil, err
		}
		key := sha256.Sum256([]byte(value))
		if publishers[key] != "" {
			return nil, nil, fmt.Errorf("duplicate Store credential")
		}
		publishers[key] = p.Publisher
	}
	verify := func(r *http.Request) string {
		values := r.Header.Values(header)
		if r.TLS == nil || len(values) != 1 {
			return ""
		}
		value := values[0]
		if header == "Authorization" {
			scheme, token, ok := strings.Cut(value, " ")
			if !ok {
				return ""
			}
			if strings.EqualFold(scheme, "basic") {
				value = "Basic " + token
			}
			if strings.EqualFold(scheme, "bearer") {
				value = "Bearer " + token
			}
		}
		return publishers[sha256.Sum256([]byte(value))]
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, verify, nil
}

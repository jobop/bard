// Package identity binds each private CA certificate to one node and namespace.
package identity

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"net/http"
	"os"
	"strings"
	"time"
)

func Load(c api.Config) (*tls.Config, error) {
	if err := Validate(c); err != nil {
		return nil, err
	}
	if c.Auth.None() {
		return nil, nil
	}
	cert, e := tls.LoadX509KeyPair(c.Cert, c.Key)
	if e != nil {
		return nil, e
	}
	pem, e := os.ReadFile(c.CA)
	if e != nil {
		return nil, e
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("invalid CA")
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13}, nil
}

// CheckNamespace keeps the peer identity used by the registry consistent with
// the local discovery, snapshot and cache keys.
func CheckNamespace(t *tls.Config, node, namespace string) error {
	cert, err := x509.ParseCertificate(t.Certificates[0].Certificate[0])
	if err != nil {
		return err
	}
	if len(cert.DNSNames) != 1 || cert.DNSNames[0] != node+"."+namespace+".bard" {
		return fmt.Errorf("certificate must identify %s.%s.bard (check node and namespace)", node, namespace)
	}
	return nil
}

func Client(t *tls.Config, id string) *http.Client {
	c := t.Clone()
	c.ServerName = id + ".bard"
	return client(&http.Transport{TLSClientConfig: c, IdleConnTimeout: 30 * time.Second})
}
func client(rt http.RoundTripper) *http.Client {
	return &http.Client{Transport: rt, Timeout: 7 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func Peer(r *http.Request) (string, string) {
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 {
		names := r.TLS.VerifiedChains[0][0].DNSNames
		if len(names) == 1 {
			p := strings.Split(names[0], ".")
			if len(p) == 3 && p[2] == "bard" && api.Name.MatchString(p[0]) && api.Name.MatchString(p[1]) {
				return p[0], p[1]
			}
		}
	}
	return "", ""
}

// Package identity binds each private CA certificate to one node and topic.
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
func Client(t *tls.Config, id string) *http.Client {
	c := t.Clone()
	c.ServerName = id + ".bard"
	return &http.Client{Transport: &http.Transport{TLSClientConfig: c, IdleConnTimeout: 30 * time.Second}, Timeout: 7 * time.Second,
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

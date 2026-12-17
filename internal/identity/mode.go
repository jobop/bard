package identity

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/jobop/bard/internal/api"
)

// None deliberately treats both labels as untrusted routing information.
// A TLS listener never accepts these headers as a fallback identity.
func PeerFor(auth api.Auth, r *http.Request) (string, string) {
	if !auth.None() {
		return Peer(r)
	}
	// Reject ambiguous labels during a coordinated routing protocol upgrade.
	if len(r.Header.Values("Bard-Scope")) != 1 || len(r.Header.Values("Bard-Topic")) != 0 {
		return "", ""
	}
	n, t := r.Header.Get("Bard-Node"), r.Header.Get("Bard-Scope")
	if !api.Name.MatchString(n) || !api.Name.MatchString(t) {
		return "", ""
	}
	return n, t
}

func Validate(c api.Config) error {
	switch c.Auth.Mode {
	case "", "mtls":
		return nil
	case "none":
		if c.Cert != "" || c.Key != "" || c.CA != "" || len(c.Nodes) > 0 {
			return fmt.Errorf("auth.mode none cannot enforce TLS credentials or a node allowlist")
		}
		for _, s := range c.Sessions {
			if len(s.Readers) > 0 {
				return fmt.Errorf("auth.mode none cannot enforce session readers")
			}
		}
		for _, s := range c.AutoPublish {
			if len(s.Readers) > 0 {
				return fmt.Errorf("auth.mode none cannot enforce autoPublish readers")
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported auth.mode %q", c.Auth.Mode)
	}
}

type labels struct {
	*http.Transport
	node, scope string
}

func (l labels) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Bard-Node", l.node)
	req.Header.Set("Bard-Scope", l.scope)
	return l.Transport.RoundTrip(req)
}

func ClientFor(c api.Config, t *tls.Config, id string) *http.Client {
	if !c.Auth.None() {
		return Client(t, id)
	}
	return client(labels{&http.Transport{IdleConnTimeout: 30 * time.Second}, c.Node, c.Scope})
}

// LocalClient uses the daemon's private Unix socket for registry traffic.
func LocalClient(c api.Config, socket string) *http.Client {
	return client(labels{&http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, c.Node, c.Scope})
}

package identity

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Peer returns routing labels. Only deploy on a trusted network.
func Peer(r *http.Request) (string, string) {
	if len(r.Header.Values("Bard-Namespace")) != 1 || len(r.Header.Values("Bard-Node")) != 1 {
		return "", ""
	}
	n, t := r.Header.Get("Bard-Node"), r.Header.Get("Bard-Namespace")
	if !api.Name.MatchString(n) || !api.Name.MatchString(t) {
		return "", ""
	}
	return n, t
}

func Validate(c api.Config) error {
	if c.Auth.Header != "" || c.Auth.Clients != nil {
		return fmt.Errorf("header and clients require HTTP Store credentials")
	}
	if c.StoreAuth().None() {
		if len(c.SDKReaders) > 0 {
			return fmt.Errorf("anonymous Store cannot enforce sdkReaders")
		}
		for _, s := range c.Sessions {
			if len(s.Readers) > 0 {
				return fmt.Errorf("anonymous Store cannot enforce session readers")
			}
		}
		for _, s := range c.AutoPublish {
			if len(s.Readers) > 0 {
				return fmt.Errorf("anonymous Store cannot enforce autoPublish readers")
			}
		}
	}
	if !c.Auth.None() {
		return fmt.Errorf("unsupported auth.mode %q", c.Auth.Mode)
	}
	return nil
}

type labels struct {
	*http.Transport
	node, namespace string
}

func (l labels) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Bard-Node", l.node)
	req.Header.Set("Bard-Namespace", l.namespace)
	return l.Transport.RoundTrip(req)
}

func ClientFor(c api.Config) *http.Client {
	return client(labels{&http.Transport{IdleConnTimeout: 30 * time.Second}, c.Node, c.Namespace})
}

// LocalClient uses the daemon's private Unix socket for registry traffic.
func LocalClient(c api.Config, socket string) *http.Client {
	return client(labels{&http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, c.Node, c.Namespace})
}

func client(rt http.RoundTripper) *http.Client {
	return &http.Client{Transport: rt, Timeout: 7 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

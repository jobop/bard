package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
)

func ValidateServers(c api.Config) error {
	if c.Server != "" && len(c.Servers) > 0 {
		return fmt.Errorf("choose server or servers")
	}
	for _, a := range addresses(c) {
		host, port, e := net.SplitHostPort(a)
		if e != nil || host == "" || port == "" || strings.ContainsAny(a, "/@?#") {
			return fmt.Errorf("expected registry host:port")
		}
	}
	return nil
}
func addresses(c api.Config) []string {
	if len(c.Servers) > 0 {
		return c.Servers
	}
	return []string{c.Server}
}

// Each control operation is a read, a lease refresh or a replace by stable key.
// Only transport errors and server failures may move it to another replica.
func (d *Daemon) registry(path string, in, out any) error {
	servers := addresses(d.lib.cfg)
	start := int(d.preferred.Load()) % len(servers)
	var last error
	for i := range servers {
		idx := (start + i) % len(servers)
		cl := *d.control
		if len(servers) > 1 {
			cl.Timeout = 4 * time.Second
		}
		var response json.RawMessage
		err := api.Call(&cl, d.lib.cfg.Auth.Scheme()+servers[idx]+path, in, &response)
		if err == nil {
			d.preferred.Store(uint32(idx))
			return json.Unmarshal(response, out)
		}
		if status, ok := err.(*api.HTTPError); ok && status.Status < http.StatusInternalServerError {
			return err
		}
		last = err
	}
	return last
}

// NewLocal keeps both registry and session traffic on the same machine.
func NewLocal(c api.Config, socket string) (*Daemon, error) {
	d, err := New(c, nil)
	if err != nil {
		return nil, err
	}
	d.control = identity.LocalClient(c, socket)
	return d, nil
}

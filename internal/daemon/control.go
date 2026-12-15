package daemon

import (
	"encoding/json"
	"fmt"
	"log"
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
	deadline := time.Now().Add(8 * time.Second)
	var last error
	for i := range servers {
		idx := (start + i) % len(servers)
		cl := *d.control
		if len(servers) > 1 {
			cl.Timeout = min(4*time.Second, time.Until(deadline))
			if cl.Timeout <= 0 {
				d.preferred.CompareAndSwap(uint32(start), uint32(idx))
				return fmt.Errorf("registry timeout: %w", last)
			}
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

// During a shared database outage each reachable replica needs its own lease.
// Keep at most one newer snapshot waiting per endpoint. Slow replicas must not
// block normal registration, select the primary, or replay an old lease later.
type mirrorUpdate struct {
	reg api.Registration
	at  time.Time
}

func (d *Daemon) mirrors() func(api.Registration) {
	c := d.lib.cfg
	outputs := make([]chan mirrorUpdate, len(c.Servers))
	if len(outputs) > 1 {
		for i, addr := range c.Servers {
			ch := make(chan mirrorUpdate, 1)
			outputs[i] = ch
			go func() {
				cl := *d.control
				cl.Timeout = 4 * time.Second
				for update := range ch {
					if time.Since(update.at) > 5*time.Second {
						continue
					}
					var ok bool
					if err := api.Call(&cl, c.Auth.Scheme()+addr+"/register", update.reg, &ok); err != nil {
						log.Printf("secondary registration %s: %v", addr, err)
					}
				}
			}()
		}
	}
	return func(reg api.Registration) {
		primary := int(d.preferred.Load())
		for i, ch := range outputs {
			if ch == nil || i == primary {
				continue
			}
			select {
			case <-ch:
			default:
			}
			ch <- mirrorUpdate{reg, time.Now()}
		}
	}
}

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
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

// One-off lookups never change the subscription, checkpoint or invocation selection.
func (d *Daemon) lookupRemote(id string, history bool) (api.Graph, error) {
	c := d.lib.cfg
	var g api.Graph
	if !api.ValidID(id) || !d.post.RowLocal() {
		return g, fmt.Errorf("invalid session or lookup requires row-local postprocessors")
	}
	q := api.Query{Session: id, Op: "fetch"}
	if history {
		q.Op = "topology"
	}
	if err := d.registry("/topology/lookup", q, &g); err != nil {
		return api.Graph{}, err
	}
	if g.Version == "" {
		return api.Graph{}, fmt.Errorf("invalid lookup response")
	}
	return d.post.Apply(c.Node, c.Namespace, g)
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
		endpoint := d.lib.cfg.Auth.Scheme() + servers[idx] + path
		var err error
		if pull, ok := in.(*indexRequest); ok {
			var next api.Graph
			err = d.pullIndex(&cl, endpoint, pull, &next)
			if err == nil {
				*out.(*api.Graph) = next
			}
		} else if graph, ok := out.(*api.Graph); ok {
			// Decode once, into an isolated target per replica attempt.
			var next api.Graph
			err = api.Call(&cl, endpoint, in, &next)
			if err == nil {
				*graph = next
			}
		} else {
			var response json.RawMessage
			err = api.Call(&cl, endpoint, in, &response)
			if err == nil {
				err = json.Unmarshal(response, out)
			}
		}
		if err == nil {
			d.preferred.Store(uint32(idx))
			return nil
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

// Only a successful replacement can advance the stamp used by the lease loop.
func (d *Daemon) register(lease *atomic.Int64, report *api.Registration) error {
	sessions, err := d.catalog()
	if err != nil {
		return err
	}
	report.Sessions = sessions
	var ok bool
	// A tiny report with no retained events is cheaper to replace directly.
	var delta api.RegistrationDelta
	useDelta := false
	if len(report.Sessions) > 1 || len(d.acknowledged.Observations) != 0 {
		delta, useDelta = api.DiffRegistration(d.acknowledged, *report)
	}
	if useDelta {
		err = d.registry("/register/delta", delta, &ok)
		var status *api.HTTPError
		if errors.As(err, &status) && (status.Status == 404 || status.Status == 409 && status.Message == api.MissingBase) {
			useDelta = false
		}
	}
	if !useDelta {
		err = d.registry("/register", *report, &ok)
	}
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("registration not acknowledged")
	}
	d.acknowledged = *report
	lease.Store(report.Stamp)
	return nil
}

// Renew independently of reporting, topology transfer and plugin failures.
// A delayed conflict for an older stamp cannot cancel a newer registration.
func (d *Daemon) keepLease(lease *atomic.Int64, ticks <-chan time.Time) {
	for range ticks {
		stamp := lease.Load()
		if stamp == 0 {
			continue
		}
		var ok bool
		if err := d.registry(fmt.Sprintf("/renew?stamp=%d", stamp), nil, &ok); err != nil {
			var status *api.HTTPError
			if errors.As(err, &status) && status.Status == http.StatusConflict {
				lease.CompareAndSwap(stamp, 0)
			}
			log.Println("lease renewal:", err)
		}
	}
}

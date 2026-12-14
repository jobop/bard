package daemon

import (
	"crypto/tls"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"github.com/jobop/bard/internal/identity"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Daemon struct {
	Discovery  *discovery.Buffer
	preferred  atomic.Uint32
	uploadMu   sync.Mutex
	fetchLocks [64]sync.Mutex
	lib        library
	control    *http.Client
	tls        *tls.Config
	mu         sync.Mutex
	graph      api.Graph
	fetched    time.Time
	failed     bool
	interval   time.Duration
	peers      sync.Map
}

func New(c api.Config, t *tls.Config) *Daemon {
	interval := time.Duration(c.SyncSeconds) * time.Second
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Daemon{Discovery: discovery.New(c), interval: interval, lib: library{cfg: c, items: map[string]*snapshot{}}, control: identity.Client(t, "registry"), tls: t}
}
func (d *Daemon) Run() {
	c := d.lib.cfg
	go func() {
		var renew, nextSync, retry time.Time
		delay := time.Second
		dirty := false
		for {
			events, changed := d.Discovery.Snapshot()
			dirty = changed || dirty
			dirty = d.lib.refresh() || dirty
			if time.Now().After(retry) && (dirty || renew.IsZero() || time.Since(renew) > 15*time.Second) {
				path := "/renew"
				var payload any
				if dirty || renew.IsZero() {
					path = "/register"
					payload = api.Registration{Observations: events, Address: c.Advertise, Sessions: d.lib.catalog()}
				}
				var ok bool
				err := d.registry(path, payload, &ok)
				if err != nil {
					log.Println("registry:", err)
					d.mu.Lock()
					d.failed = true
					d.mu.Unlock()
					renew = time.Time{}
					nextSync = time.Time{}
					retry = time.Now().Add(delay)
					delay = min(delay*2, 15*time.Second)
				} else {
					renew = time.Now()
					dirty = false
					delay = time.Second

				}
			}
			if time.Now().After(nextSync) && !renew.IsZero() {
				nextSync = time.Now().Add(d.interval)
				if d.syncGraph() {
					renew = time.Time{}
					nextSync = time.Time{}
				}
			}
			time.Sleep(time.Second)
		}
	}()
}
func (d *Daemon) Remote(w http.ResponseWriter, r *http.Request) {
	n, t := identity.Peer(r)
	id := strings.TrimPrefix(r.URL.Path, api.Files)
	if n == "" || t != d.lib.cfg.Topic || id == r.URL.Path || !api.ValidID(id) || r.Method != "GET" {
		http.Error(w, "denied", 403)
		return
	}
	item, e := d.lib.read(n, api.Query{Session: id, Version: r.URL.Query().Get("version")})
	if e != nil {
		if e.Error() == "stale version" {
			http.Error(w, e.Error(), 409)
		} else {
			http.Error(w, e.Error(), 403)
		}
		return
	}
	api.SendFile(w, r, item.meta, item.data)
}
func (d *Daemon) syncGraph() bool {
	d.mu.Lock()
	version := d.graph.Version
	d.mu.Unlock()
	var g api.Graph
	err := d.registry("/topology?since="+url.QueryEscape(version), nil, &g)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failed = err != nil
	if err != nil {
		return err.Error() == "register again"
	}
	// Policy is refreshed even when the graph revision has not changed.
	if g.Unchanged {
		d.graph.MaxSessionUploadBytes = g.MaxSessionUploadBytes
	} else {
		d.graph = g
	}
	d.fetched = time.Now()
	return false
}
func (d *Daemon) topology() (api.Graph, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fetched.IsZero() {
		return api.Graph{}, fmt.Errorf("topology not yet synchronized")
	}
	g := d.graph
	g.SyncedAt = d.fetched.UTC().Format(time.RFC3339)
	g.Stale = d.failed || time.Since(d.fetched) > 2*d.interval
	return g, nil
}

// Upstream follows dependency direction, which can be opposite to the arrow.
func upstream(g api.Graph, current string) api.Graph {
	out := api.Graph{MaxSessionUploadBytes: g.MaxSessionUploadBytes, Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Sessions: map[string]api.Meta{}}
	for _, e := range g.Edges {
		a, b := e[0], e[2]
		switch e[1] {
		case "depends_on", "forked_from":
			a, b = b, a
		case "delegates", "hands_off":
		default:
			continue
		}
		if b == current {
			out.Sessions[a] = g.Sessions[a]
			out.Edges = append(out.Edges, e)
		}
	}
	return out
}
func (d *Daemon) dispatch(q api.Query) (any, error) {
	c := d.lib.cfg
	switch q.Op {
	case "upload":
		return d.upload(q.Session)
	case "local":
		return d.lib.catalog(), nil
	case "topology", "upstream":
		g, e := d.topology()
		if e != nil {
			return nil, e
		}
		if q.Op == "upstream" {
			if e := selectCall(&g, &q); e != nil {
				return nil, e
			}
			if _, ok := g.Sessions[q.Current]; !ok || !strings.HasPrefix(q.Current, c.Node+"/") {
				return nil, fmt.Errorf("unknown current session")
			}
			return upstream(g, q.Current), nil
		}
		if q.Since == g.Version {
			return api.Graph{MaxSessionUploadBytes: g.MaxSessionUploadBytes, Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Unchanged: true}, nil
		}
		return g, nil
	case "fetch":
		return d.fetch(q)
	}
	return nil, fmt.Errorf("unknown operation")
}
func (d *Daemon) Local(w http.ResponseWriter, r *http.Request) {
	var q api.Query
	if !api.Decode(w, r, &q) {
		return
	}
	result, e := d.dispatch(q)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	api.Reply(w, result)
}

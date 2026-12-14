package daemon

import (
	"crypto/tls"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Daemon struct {
	uploadMu sync.Mutex
	lib      library
	control  *http.Client
	tls      *tls.Config
	mu       sync.Mutex
	graph    api.Graph
	fetched  time.Time
	failed   bool
	interval time.Duration
	peers    sync.Map
}

func New(c api.Config, t *tls.Config) *Daemon {
	interval := time.Duration(c.SyncSeconds) * time.Second
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Daemon{interval: interval, lib: library{cfg: c, items: map[string]*snapshot{}}, control: identity.Client(t, "registry"), tls: t}
}
func (d *Daemon) Run() {
	c := d.lib.cfg
	go func() {
		var renew, nextSync, retry time.Time
		delay := time.Second
		dirty := false
		for {
			dirty = d.lib.refresh() || dirty
			if time.Now().After(retry) && (dirty || renew.IsZero() || time.Since(renew) > 15*time.Second) {
				path := "/renew"
				var payload any
				if dirty || renew.IsZero() {
					path = "/register"
					payload = api.Registration{Address: c.Advertise, Sessions: d.lib.catalog()}
				}
				var ok bool
				err := api.Call(d.control, "https://"+c.Server+path, payload, &ok)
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
	if n == "" || t != d.lib.cfg.Topic || r.Method != "POST" || r.URL.Path != "/read" {
		http.Error(w, "denied", 403)
		return
	}
	var q api.Query
	if !api.Decode(w, r, &q) {
		return
	}
	p, e := d.lib.read(n, q)
	if e != nil {
		http.Error(w, e.Error(), 403)
		return
	}
	api.Reply(w, p)
}
func (d *Daemon) syncGraph() bool {
	d.mu.Lock()
	version := d.graph.Version
	d.mu.Unlock()
	var g api.Graph
	err := api.Call(d.control, "https://"+d.lib.cfg.Server+"/topology?since="+url.QueryEscape(version), nil, &g)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failed = err != nil
	if err != nil {
		return err.Error() == "register again"
	}
	if !g.Unchanged {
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
	out := api.Graph{Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Sessions: map[string]api.Meta{}}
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
			if _, ok := g.Sessions[q.Current]; !ok || !strings.HasPrefix(q.Current, c.Node+"/") {
				return nil, fmt.Errorf("unknown current session")
			}
			return upstream(g, q.Current), nil
		}
		if q.Since == g.Version {
			return api.Graph{Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Unchanged: true}, nil
		}
		return g, nil
	case "read":
		if !api.ValidID(q.Session) {
			return nil, fmt.Errorf("invalid session")
		}
		owner, _, _ := strings.Cut(q.Session, "/")
		d.lib.RLock()
		_, present := d.lib.items[q.Session]
		d.lib.RUnlock()
		if owner == c.Node && present {
			return d.lib.read(owner, q)
		}
		// Never call the registry on the data path.
		d.mu.Lock()
		m, ok := d.graph.Sessions[q.Session]
		d.mu.Unlock()
		if !ok {
			return nil, fmt.Errorf("session missing from topology cache")
		}
		if !m.Readable {
			return nil, fmt.Errorf("access denied")
		}
		path := "/read"
		if m.Retrieval == "http" {
			if m.Address == "" || m.Address != c.Archive {
				return nil, fmt.Errorf("untrusted archive endpoint")
			}
			owner = "archive"
			path = "/v1/read"
		}
		client, ok := d.peers.Load(owner)
		if !ok {
			client, _ = d.peers.LoadOrStore(owner, identity.Client(d.tls, owner+"."+c.Topic))
		}
		var p api.Page
		err := api.Call(client.(*http.Client), "https://"+m.Address+path, q, &p)
		if err != nil {
			return nil, err
		}
		if p.Version != q.Version || p.Session != q.Session {
			return nil, fmt.Errorf("unexpected response")
		}
		return p, nil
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

package daemon

import (
	"crypto/tls"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"github.com/jobop/bard/internal/extension"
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
	reports        extension.Reports
	post           extension.Chain
	remoteVersion  string
	syncMu, missMu sync.Mutex
	lastMiss       time.Time
	Discovery      *discovery.Buffer
	preferred      atomic.Uint32
	uploadMu       sync.Mutex
	fetchLocks     [64]sync.Mutex
	lib            library
	control        *http.Client
	tls            *tls.Config
	mu             sync.Mutex
	graph          api.Graph
	fetched        time.Time
	failed         bool
	interval       time.Duration
	peers          sync.Map
}

func New(c api.Config, t *tls.Config) (*Daemon, error) {
	reports, err := extension.NewReports(c)
	if err != nil {
		return nil, fmt.Errorf("reportPlugins: %w", err)
	}
	post, err := extension.NewChain("daemon", c.TopologyPostprocessors)
	if err != nil {
		return nil, fmt.Errorf("topologyPostprocessors: %w", err)
	}
	interval := time.Duration(c.SyncSeconds) * time.Second
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Daemon{reports: reports, post: post, Discovery: discovery.New(c), interval: interval, lib: library{cfg: c, items: map[string]*snapshot{}}, control: identity.ClientFor(c, t, "registry"), tls: t}, nil
}

// Prepare a detached report. Re-registration and publication use the same rules.
func (d *Daemon) catalog() (map[string]api.Meta, error) {
	rows := d.lib.catalog()
	for id, m := range rows {
		entry, err := d.reports.Apply(id, m)
		if err != nil {
			return nil, err
		}
		rows[id] = entry
	}
	return rows, nil
}

func (d *Daemon) Run() {
	c := d.lib.cfg
	for _, src := range c.AutoPublish {
		if src.AutoArchive {
			go d.archiveLoop()
			break
		}
	}
	go func() {
		var renew, nextSync, retry time.Time
		delay := time.Second
		dirty := false
		for {
			events, changed := d.Discovery.Snapshot()
			dirty = changed || dirty
			dirty = d.lib.refreshAuto(d.Discovery.Bindings()) || dirty
			dirty = d.lib.refresh() || dirty
			if time.Now().After(retry) && (dirty || renew.IsZero() || time.Since(renew) > 15*time.Second) {
				path := "/renew"
				var payload any
				var err error
				if dirty || renew.IsZero() {
					path = "/register"
					var sessions map[string]api.Meta
					sessions, err = d.catalog()
					payload = api.Registration{Observations: events, Address: c.Advertise, Sessions: sessions}
				}
				var ok bool
				if err == nil {
					err = d.registry(path, payload, &ok)
				}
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
					if dirty {
						nextSync = time.Time{}
					}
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
	n, t := identity.PeerFor(d.lib.cfg.Auth, r)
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
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	version := d.remoteVersion
	if version == "" {
		version = d.graph.Version
	}
	d.mu.Unlock()
	var g api.Graph
	err := d.registry("/topology?since="+url.QueryEscape(version), nil, &g)
	remote := g.Version
	calls, parents := g.Calls, g.PendingParents
	if err == nil && g.Unchanged && (remote != version || version == "") {
		err = fmt.Errorf("unexpected unchanged topology")
	}
	if err == nil && !g.Unchanged {
		c := d.lib.cfg
		g, err = d.post.Apply(c.Node, c.Topic, g)
		if err != nil {
			log.Printf("topology postprocessing failed: %v", err)
		} else {
			g.Version = d.post.Version(c.Node, c.Topic, remote)
		}
	}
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
		if d.Discovery != nil {
			// Receipt confirmation uses the server response, independent of local display rules.
			d.Discovery.Confirm(calls, parents...)
		}
		g.PendingParents = nil
		d.remoteVersion = remote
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

func (d *Daemon) dispatch(q api.Query) (any, error) {
	switch q.Op {
	case "upload":
		return d.upload(q.Session)
	case "local":
		return d.catalog()
	case "upstream":
		return d.current(q)
	case "topology":
		g, e := d.topology()
		if e != nil {
			return nil, e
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
	var result any
	var e error
	if q.Op == "finalize" {
		result, e = d.finalize(r.Context(), q)
	} else {
		result, e = d.dispatch(q)
	}
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	api.Reply(w, result)
}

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
	topologyPath, topologyScope string
	retention                   atomic.Int64
	reports                     extension.Reports
	post                        extension.Chain
	remoteVersion               string
	syncMu, missMu              sync.Mutex
	lastMiss                    time.Time
	Discovery                   *discovery.Buffer
	preferred                   atomic.Uint32
	uploadMu                    sync.Mutex
	fetchLocks                  [64]sync.Mutex
	cacheMu                     sync.Mutex
	lib                         library
	control                     *http.Client
	tls                         *tls.Config
	mu                          sync.Mutex
	graph                       api.Graph
	fetched                     time.Time
	failed                      bool
	interval                    time.Duration
	peers                       sync.Map
}

func New(c api.Config, t *tls.Config) (*Daemon, error) {
	if c.CacheMaxBytes < 0 || c.CacheMaxFiles < 0 || c.CacheIdleSeconds < 0 || c.CacheIdleSeconds > 31536000 {
		return nil, fmt.Errorf("invalid cache limits")
	}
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
	d.retention.Store(d.Discovery.Policy())
	c := d.lib.cfg
	if c.CacheDir != "" {
		go func() {
			for {
				if err := d.expireCache(time.Now()); err != nil {
					log.Println("cache expiry:", err)
				}
				time.Sleep(time.Minute)
			}
		}()
	}
	for _, src := range c.AutoPublish {
		if src.AutoArchive {
			go d.archiveLoop()
			break
		}
	}
	// Keep local discovery and checkpointing independent of remote timeouts.
	// One complete pending snapshot is enough, even during a long outage.
	updates := make(chan []api.Observation, 1)
	go func() {
		first := true
		for {
			ttl := d.retention.Load()
			starts := d.Discovery.Starts(time.Now().Unix(), ttl)
			events, changed := d.Discovery.Snapshot()
			if ttl == 0 {
				ttl = api.DefaultRetention
			}
			dirty := d.lib.setLeases(starts, ttl)
			if err := d.Discovery.Flush(); err != nil {
				log.Println("discovery checkpoint:", err)
			}
			dirty = changed || dirty
			dirty = d.lib.refreshAuto(d.Discovery.Bindings()) || dirty
			dirty = d.lib.refresh() || dirty

			if dirty || first {
				select {
				case <-updates:
				default:
				}
				updates <- events
				first = false
			}
			time.Sleep(time.Second)
		}
	}()
	go func() {
		var stamp, mirrored int64
		var lastMirror time.Time
		var latest api.Registration
		mirror := d.mirrors()
		var renew, nextSync, retry time.Time
		delay := time.Second
		events := <-updates
		dirty := true
		for {
			select {
			case events = <-updates:
				dirty = true
			default:
			}
			if time.Now().After(retry) && (dirty || renew.IsZero() || time.Since(renew) > 15*time.Second) {
				path := fmt.Sprintf("/renew?stamp=%d", stamp)
				var payload any
				var err error
				if dirty || renew.IsZero() {
					path = "/register"
					var sessions map[string]api.Meta
					sessions, err = d.catalog()
					stamp = max(stamp+1, time.Now().UnixMicro())
					payload = api.Registration{Stamp: stamp, Recovered: d.Discovery.Recovered, Observations: events, Address: c.Advertise, Sessions: sessions}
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
					if path == "/register" {
						latest = payload.(api.Registration)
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
				} else {
					d.mu.Lock()
					if d.failed {
						nextSync = time.Now().Add(delay)
						delay = min(delay*2, 15*time.Second)
					} else {
						delay = time.Second
					}
					d.mu.Unlock()
				}
			}
			d.mu.Lock()
			isolated := d.graph.Degraded && !d.failed
			d.mu.Unlock()
			if !isolated {
				lastMirror = time.Time{}
			}
			if isolated && !renew.IsZero() && (latest.Stamp != mirrored || time.Since(lastMirror) >= 15*time.Second) {
				mirror(latest)
				lastMirror = time.Now()
				mirrored = latest.Stamp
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
	// Replace the whole view after a gap, including deletions.
	if d.failed {
		version = ""
	}
	d.mu.Unlock()
	var g api.Graph
	err := d.registry("/topology?since="+url.QueryEscape(version), nil, &g)
	remote := g.Version
	calls, parents := g.Calls, g.PendingParents
	if err == nil && (remote == "" || g.Unchanged && remote != version) {
		err = fmt.Errorf("invalid topology revision")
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
	d.failed = err != nil
	if err != nil {
		d.mu.Unlock()
		return err.Error() == "register again"
	}
	// Policy is refreshed even when the graph revision has not changed.
	if g.RetentionSeconds > 0 && g.RetentionSeconds <= 31536000 {
		d.retention.Store(g.RetentionSeconds)
	}
	if g.Unchanged {
		d.graph.Degraded = g.Degraded
		d.graph.RetentionSeconds = g.RetentionSeconds
		d.graph.MaxSessionUploadBytes = g.MaxSessionUploadBytes
	} else {
		if d.Discovery != nil {
			// Receipt confirmation uses the server response, independent of local display rules.
			d.Discovery.Confirm(calls, parents...)
		}
		g.PendingParents = nil
		d.remoteVersion = remote
		d.graph = g
		d.prunePeers(g)
	}
	d.fetched = time.Now()
	at := d.fetched
	d.mu.Unlock()
	if !g.Unchanged {
		if err := d.saveTopology(g, at); err != nil {
			log.Print("topology checkpoint: ", err)
		}
	}
	return false
}
func (d *Daemon) topology() (api.Graph, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fetched.IsZero() {
		return api.Graph{}, fmt.Errorf("topology not yet synchronized")
	}
	g, _ := d.graph.Active(time.Now().Unix())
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
			return api.Graph{Degraded: g.Degraded, MaxSessionUploadBytes: g.MaxSessionUploadBytes, Version: g.Version, Stale: g.Stale, SyncedAt: g.SyncedAt, Unchanged: true}, nil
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

// Discard clients for temporary agents that left the readable directory.
// CloseIdleConnections does not interrupt a fetch already in progress.
func (d *Daemon) prunePeers(g api.Graph) {
	var live map[string]bool
	d.peers.Range(func(key, value any) bool {
		if live == nil {
			live = map[string]bool{}
			for id, m := range g.Sessions {
				if !m.Readable {
					continue
				}
				if m.Retrieval == "http" {
					if m.LiveAddress != "" {
						owner, _, _ := strings.Cut(id, "/")
						live[owner] = true
					}
					live["archive"] = true
				} else if m.Retrieval == "daemon" {
					owner, _, _ := strings.Cut(id, "/")
					live[owner] = true
				}
			}
		}
		if !live[key.(string)] && d.peers.CompareAndDelete(key, value) {
			value.(*http.Client).CloseIdleConnections()
		}
		return true
	})
}

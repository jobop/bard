// Package server holds live and archived directory metadata.
package server

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/extension"
	"github.com/jobop/bard/internal/identity"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type lease struct {
	revision int64
	api.Registration
	until time.Time
}
type Registry struct {
	ages        map[string]ageWindow
	filters     extension.Chain
	shared      *cluster
	uploadLimit int
	write       sync.Mutex
	saved       map[string]archived
	nextSweep   time.Time
	mu          sync.Mutex
	cfg         api.Config
	nodes       map[string]lease
	revisions   map[string]uint64
}

func New(c api.Config) (*Registry, error) {
	if err := identity.Validate(c); err != nil {
		return nil, err
	}
	if c.MaxArchiveEvidence < 0 {
		return nil, fmt.Errorf("maxArchiveEvidence must be nonnegative")
	}
	if c.MaxArchivedSessions < 0 {
		return nil, fmt.Errorf("maxArchivedSessions must be nonnegative")
	}
	// Read the legacy TTL only when the unified policy was omitted.
	if c.RetentionSeconds == 0 {
		c.RetentionSeconds = c.CallTTLSeconds
	}
	if c.RetentionSeconds == 0 {
		c.RetentionSeconds = api.DefaultRetention
	}
	if c.RetentionSeconds < 1 || c.RetentionSeconds > 31536000 || c.CallIdleSeconds < 0 || c.CallTTLSeconds < 0 {
		return nil, fmt.Errorf("invalid retentionSeconds (1 to 31536000 seconds)")
	}
	limit := 1 << 20
	if c.MaxSessionUploadBytes != nil {
		limit = *c.MaxSessionUploadBytes
	}
	if limit < 1 || limit > api.MaxFile {
		return nil, fmt.Errorf("maxSessionUploadBytes must be between 1 and %d", api.MaxFile)
	}
	filters, err := extension.NewChain("server", c.TopologyFilters)
	if err != nil {
		return nil, fmt.Errorf("topologyFilters: %w", err)
	}
	return &Registry{ages: map[string]ageWindow{}, filters: filters, uploadLimit: limit, cfg: c, nodes: map[string]lease{}, revisions: map[string]uint64{}}, nil
}
func (s *Registry) accepts(n, t string) bool {
	return api.Name.MatchString(n) && api.Name.MatchString(t) && (s.cfg.Auth.None() || s.cfg.Nodes[n] == t)
}
func (s *Registry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" && r.URL.Path == "/livez" {
		api.Reply(w, true)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/syncz" {
		if c := s.shared; c != nil {
			ok := c.synced()
			w.Header().Set("Content-Type", "application/json")
			if !ok {
				w.WriteHeader(503)
			}
			api.Reply(w, map[string]any{
				"synchronized": ok, "pending": c.pending.Load(), "last_success": c.lastSuccess.Load(),
				"read_only": c.readOnly.Load(), "write_failed": c.writeFailed.Load(),
				"last_audit": c.lastAudit.Load(), "repaired_keys": c.repairs.Load(),
				"directory_revision": c.appliedDirectory.Load(), "lease_revision": c.appliedLease.Load(),
			})
		} else {
			api.Reply(w, map[string]any{"synchronized": true, "pending": 0})
		}
		return
	}
	if s.shared != nil && !s.shared.ready() {
		http.Error(w, "registry not synchronized", 503)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/readyz" {
		api.Reply(w, true)
		return
	}
	n, t := identity.PeerFor(s.cfg.Auth, r)
	if !s.accepts(n, t) || r.Method != "POST" {
		http.Error(w, "denied", 403)
		return
	}
	var reg api.Registration
	switch r.URL.Path {
	case "/archive-check":
		if s.shared != nil && !s.shared.synced() {
			http.Error(w, "archive confirmation requires synchronization", 503)
			return
		}
		s.archiveCheck(w, r, n, t)
		return
	case "/publish":
		s.publish(w, r, n, t)
		return
	case "/register":
		if !api.Decode(w, r, &reg) {
			return
		}
		_, _, err := net.SplitHostPort(reg.Address)
		if err != nil || len(reg.Sessions) > 128 || strings.ContainsAny(reg.Address, "/@?#") {
			http.Error(w, "invalid registration", 400)
			return
		}
		if len(reg.Observations) > api.MaxObservations {
			http.Error(w, "too many observations", 400)
			return
		}
		for _, event := range reg.Observations {
			if !event.Valid(n) {
				http.Error(w, "invalid observation", 400)
				return
			}
		}
		for id, m := range reg.Sessions {
			now := time.Now().Unix()
			if m.StartedAt <= 0 {
				m.StartedAt = now
			}
			m.StartedAt = min(now, m.StartedAt)
			m.ExpiresAt = m.StartedAt + s.cfg.RetentionSeconds
			reg.Sessions[id] = m
			if !api.ValidID(id) || !strings.HasPrefix(id, n+"/") || !m.Valid() {
				http.Error(w, "invalid session", 400)
				return
			}
		}
	case "/renew", "/topology":
	default:
		http.NotFound(w, r)
		return
	}
	if s.shared != nil && r.URL.Path != "/topology" {
		s.updateLocal(w, r, n, t, reg)
		return
	}
	if r.URL.Path != "/topology" {
		s.mu.Lock()
		now := time.Now()
		l, ok := s.nodes[t+"/"+n]
		if r.URL.Path == "/register" {
			l.Registration = reg
			s.revisions[t]++
		} else if !ok || now.After(l.until) {
			s.mu.Unlock()
			http.Error(w, "register again", 409)
			return
		}
		l.until = now.Add(45 * time.Second)
		s.nodes[t+"/"+n] = l
		s.trackLease(l.until)
		s.mu.Unlock()
		api.Reply(w, true)
		return
	}
	s.topology(w, r, n, t, false)
}

func (s *Registry) topology(w http.ResponseWriter, r *http.Request, n, t string, web bool) {
	s.mu.Lock()
	now := time.Now()
	degraded := s.shared != nil && !s.shared.synced()
	if !now.Before(s.nextSweep) {
		s.nextSweep = time.Time{}
		for id, l := range s.nodes {
			if !now.Before(l.until) {
				if s.shared != nil {
					s.apply("nodes/"+id, nil, 0, true)
					continue
				}
				delete(s.nodes, id)
				topic, _, _ := strings.Cut(id, "/")
				s.revisions[topic]++
			} else {
				s.trackLease(l.until)
			}
		}
	}
	if _, ok := s.nodes[t+"/"+n]; !ok && !web {
		s.mu.Unlock()
		http.Error(w, "register again", 409)
		return
	}
	version := fmt.Sprintf("%d-%d", epoch, s.revisions[t])
	if s.shared != nil {
		version = s.shared.version(t)
	}
	window := s.ages[t]
	cached := s.filters.Version(n, t, window.version)
	if window.valid(version, now.Unix()) && cached == r.URL.Query().Get("since") {
		s.mu.Unlock()
		if web {
			api.Reply(w, map[string]any{"degraded": degraded, "unchanged": true, "now": now.Unix()})
			return
		}
		api.Reply(w, api.Graph{Degraded: degraded, RetentionSeconds: s.cfg.RetentionSeconds, MaxSessionUploadBytes: s.uploadLimit, Version: cached, Unchanged: true})
		return
	}
	g := api.Graph{Degraded: degraded, RetentionSeconds: s.cfg.RetentionSeconds, MaxSessionUploadBytes: s.uploadLimit, Version: version, Sessions: map[string]api.Meta{}}
	var observations []api.Observation
	for key, l := range s.nodes {
		topic, owner, _ := strings.Cut(key, "/")
		if topic != t {
			continue
		}
		observations = append(observations, l.Observations...)
		for id, m := range l.Sessions {
			m.Readable = s.cfg.Auth.None() || owner == n || slices.Contains(m.Readers, n)
			m.Retrieval = "daemon"
			m.Address = ""
			m.LiveAddress = ""
			if m.Readable {
				m.Address = l.Address
			}
			g.Sessions[id] = m
		}
	}
	s.archives(g, n, t, &observations)
	s.mu.Unlock()
	joinCalls(&g, observations, s.cfg.RetentionSeconds)
	g, next := g.Active(now.Unix())
	s.mu.Lock()
	s.ages[t] = ageWindow{base: version, version: g.Version, next: next}
	s.mu.Unlock()
	g.Version = s.filters.Version(n, t, g.Version)
	g.PendingParents = unmatchedParents(observations, n)
	for id, m := range g.Sessions {
		if !m.Readable {
			m.Description = ""
			m.Metadata = nil
		}
		m.Readers = nil
		g.Sessions[id] = m
	}
	view, err := s.filters.Apply(n, t, g)
	if err != nil {
		http.Error(w, "topology filter failed", http.StatusInternalServerError)
		return
	}
	if web {
		s.webView(w, view, n, t)
		return
	}
	api.Reply(w, view)
}

var epoch = time.Now().UnixNano()

// Remember the earliest possible expiry so conditional probes do not scan
// every live node. An early wakeup after renewal is harmless.
func (s *Registry) trackLease(until time.Time) {
	if s.nextSweep.IsZero() || until.Before(s.nextSweep) {
		s.nextSweep = until
	}
}

// Package server holds live and archived directory metadata.
package server

import (
	"encoding/json"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/extension"
	"github.com/jobop/bard/internal/identity"
	"net"
	"net/http"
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
	routes      map[string]*routingIndex
	ages        map[string]ageWindow
	responses   topologyCache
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
	serial      uint64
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
	var base int64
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
	case "/register", "/register/delta":
		if r.URL.Path == "/register/delta" {
			var patch api.RegistrationDelta
			if !api.Decode(w, r, &patch) {
				return
			}
			s.mu.Lock()
			previous := s.nodes[t+"/"+n]
			s.mu.Unlock()
			var ok bool
			reg, ok = patch.Apply(previous.Registration)
			if !ok || !previous.until.After(time.Now()) {
				http.Error(w, api.MissingBase, 409)
				return
			}
			base = patch.Base
		} else if !api.Decode(w, r, &reg) {
			return
		}
		_, _, err := net.SplitHostPort(reg.Address)
		if err != nil || len(reg.Sessions) > api.MaxNodeSessions || strings.ContainsAny(reg.Address, "/@?#") {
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
		// A patch must never grow a node beyond the full retry budget.
		if base != 0 {
			encoded, err := json.Marshal(reg)
			if err != nil || len(encoded) > api.MaxRegistration {
				http.Error(w, "registration exceeds byte limit", 413)
				return
			}
		}
	case "/topology/related", "/topology/lookup":
		s.subscription(w, r, n, t)
		return
	case "/renew", "/topology":
	default:
		http.NotFound(w, r)
		return
	}
	if s.shared != nil && r.URL.Path != "/topology" {
		s.updateLocal(w, r, n, t, reg, base)
		return
	}
	if r.URL.Path != "/topology" {
		s.mu.Lock()
		now := time.Now()
		l, ok := s.nodes[t+"/"+n]
		if base != 0 && (!l.until.After(now) || l.Stamp != base) {
			s.mu.Unlock()
			http.Error(w, api.MissingBase, 409)
			return
		}
		if r.URL.Path != "/renew" {
			if l.until.After(now) && reg.Stamp > 0 && reg.Stamp < l.Stamp {
				s.mu.Unlock()
				http.Error(w, "stale registration", 409)
				return
			}
			l.Registration = reg
			s.bump(t)
		} else if !ok || now.After(l.until) || r.URL.Query().Get("stamp") != "" && r.URL.Query().Get("stamp") != fmt.Sprint(l.Stamp) {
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

// Caller holds s.mu. Lease expiry must run even on a response cache hit.
func (s *Registry) expireLeases(now time.Time) {
	if !now.Before(s.nextSweep) {
		s.nextSweep = time.Time{}
		removed := false
		for id, l := range s.nodes {
			if !now.Before(l.until) {
				removed = true
				if s.shared != nil {
					s.apply("nodes/"+id, nil, 0, true)
					continue
				}
				delete(s.nodes, id)
				namespace, _, _ := strings.Cut(id, "/")
				s.bump(namespace)
			} else {
				s.trackLease(l.until)
			}
		}
		if removed {
			s.pruneNamespaces()
		}
	}
}

var epoch = time.Now().UnixNano()

// Remember the earliest possible expiry so conditional probes do not scan
// every live node. An early wakeup after renewal is harmless.
func (s *Registry) trackLease(until time.Time) {
	if s.nextSweep.IsZero() || until.Before(s.nextSweep) {
		s.nextSweep = until
	}
}

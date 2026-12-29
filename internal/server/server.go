// Package server holds live and archived directory metadata.
package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/extension"
	"github.com/jobop/bard/internal/identity"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"
)

type lease struct {
	revision int64
	report   []api.Observation // local delta base only, never used for topology
	api.Registration
	until time.Time
}
type Registry struct {
	streams     *sql.DB
	streamWrite sync.Mutex
	routes      map[string]*routingIndex
	ages        map[string]ageWindow
	responses   topologyCache
	filters     extension.Chain
	shared      *cluster
	uploadLimit int
	write       sync.Mutex
	saved       map[string]archived
	nextSweep   time.Time
	catalogDue  int64
	lastGC      int64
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
	c.Archives = maps.Clone(c.Archives)
	for namespace, address := range c.Archives {
		if strings.Contains(address, "://") {
			u, err := api.HTTPBase(address)
			if err != nil {
				return nil, err
			}
			c.Archives[namespace] = u.String()
		}
	}
	if c.MaxArchiveEvidence < 0 {
		return nil, fmt.Errorf("maxArchiveEvidence must be nonnegative")
	}
	if c.MaxArchivedSessions < 0 {
		return nil, fmt.Errorf("maxArchivedSessions must be nonnegative")
	}
	if c.SessionTTLSeconds == 0 {
		c.SessionTTLSeconds = api.DefaultRetention
	}
	if c.CallTTLSeconds == 0 {
		c.CallTTLSeconds = api.DefaultRetention
	}
	if c.CallTTLSeconds < 1 || c.SessionTTLSeconds > 31536000 || c.SessionTTLSeconds < c.CallTTLSeconds {
		return nil, fmt.Errorf("require 1 <= callTTLSeconds <= sessionTTLSeconds <= 31536000")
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
	return api.Name.MatchString(n) && api.Name.MatchString(t)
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
	n, t := identity.Peer(r)
	if !s.accepts(n, t) || r.Method != "POST" {
		http.Error(w, "denied", 403)
		return
	}
	s.reclaim(time.Now())
	var reg api.Registration
	var base int64
	publisher := n
	if stream := r.URL.Query().Get("stream"); stream != "" {
		if !api.Version.MatchString(stream) {
			http.Error(w, "invalid event stream", 400)
			return
		}
		publisher += "/" + stream
	}
	if strings.HasPrefix(r.URL.Path, "/sdk/") {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	}
	switch r.URL.Path {
	case "/sdk/lifecycle":
		s.sdkLifecycle(w, r, n, t)
		return
	case "/sdk/prepare":
		s.sdkPrepare(w, r, n, t)
		return
	case "/sdk/recover":
		s.recoverSDK(w, r, n, t)
		return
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
			previous := s.nodes[t+"/"+publisher]
			s.mu.Unlock()
			if s.shared != nil {
				previous.Observations = previous.report
			}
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
		if len(reg.Sessions) > api.MaxNodeSessions {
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
			m.ExpiresAt = m.StartedAt + s.cfg.SessionTTLSeconds
			if (m.Retrieval != "" || m.Address != "") && !s.acceptsArchive(t, m) {
				http.Error(w, "invalid store", 400)
				return
			}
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
	case "/topology/related", "/topology/lookup", "/sdk/upstream":
		s.subscription(w, r, n, t)
		return
	case "/topology":
	default:
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/topology" {
		s.topology(w, r, n, t, false)
		return
	}
	s.registerStream(w, r, publisher, t, reg, base, true)
}

func (s *Registry) registerStream(w http.ResponseWriter, r *http.Request, publisher, t string, reg api.Registration, base int64, result any) {
	if s.shared != nil {
		s.updateLocal(w, r, publisher, t, reg, base, result)
		return
	}
	if s.streams != nil {
		s.streamWrite.Lock()
		defer s.streamWrite.Unlock()
	}
	s.mu.Lock()
	now := time.Now()
	l := s.nodes[t+"/"+publisher]
	if base != 0 && (!l.until.After(now) || l.Stamp != base) {
		s.mu.Unlock()
		http.Error(w, api.MissingBase, 409)
		return
	}
	if isEventKey(publisher) && l.until.After(now) {
		if reg.Stamp >= l.Stamp {
			s.mu.Unlock()
			api.Reply(w, result)
			return
		}
	} else if l.until.After(now) && reg.Stamp > 0 && reg.Stamp < l.Stamp {
		s.mu.Unlock()
		http.Error(w, "stale registration", 409)
		return
	}
	if reg.Stamp > 0 && reg.Stamp == l.Stamp && l.until.After(now) {
		s.mu.Unlock()
		api.Reply(w, result)
		return
	}
	l.Registration = reg
	l.until = streamDeadline(reg, now, s.cfg.CallTTLSeconds, s.cfg.SessionTTLSeconds, isEventKey(publisher))
	if s.streams != nil {
		s.mu.Unlock()
		if err := s.saveStream(t+"/"+publisher, l); err != nil {
			http.Error(w, "stream persistence failed", 503)
			return
		}
		s.mu.Lock()
	}
	s.bump(t)
	s.nodes[t+"/"+publisher] = l
	s.trackLease(l.until)
	s.mu.Unlock()
	api.Reply(w, result)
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

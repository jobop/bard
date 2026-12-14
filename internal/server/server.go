// Package server holds live and archived directory metadata.
package server

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type lease struct {
	api.Registration
	until time.Time
}
type Registry struct {
	shared      *cluster
	uploadLimit int
	write       sync.Mutex
	saved       map[string]api.Meta
	lastSweep   time.Time
	mu          sync.Mutex
	cfg         api.Config
	nodes       map[string]lease
	revisions   map[string]uint64
}

func New(c api.Config) (*Registry, error) {
	limit := 1 << 20
	if c.MaxSessionUploadBytes != nil {
		limit = *c.MaxSessionUploadBytes
	}
	if limit < 1 || limit > api.MaxFile {
		return nil, fmt.Errorf("maxSessionUploadBytes must be between 1 and %d", api.MaxFile)
	}
	return &Registry{uploadLimit: limit, cfg: c, nodes: map[string]lease{}, revisions: map[string]uint64{}}, nil
}
func (s *Registry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" && r.URL.Path == "/livez" {
		api.Reply(w, true)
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
	if !api.Name.MatchString(n) || !api.Name.MatchString(t) || s.cfg.Nodes[n] != t || r.Method != "POST" {
		http.Error(w, "denied", 403)
		return
	}
	var reg api.Registration
	switch r.URL.Path {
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
		s.shared.update(w, r, n, t, reg)
		return
	}
	s.mu.Lock()
	now := time.Now()
	if r.URL.Path != "/topology" {
		l, ok := s.nodes[n]
		if r.URL.Path == "/register" {
			l.Registration = reg
			s.revisions[t]++
		} else if !ok || now.After(l.until) {
			s.mu.Unlock()
			http.Error(w, "register again", 409)
			return
		}
		l.until = now.Add(45 * time.Second)
		s.nodes[n] = l
		s.mu.Unlock()
		api.Reply(w, true)
		return
	}
	if s.shared == nil && now.Sub(s.lastSweep) >= time.Second {
		s.lastSweep = now
		for id, l := range s.nodes {
			if now.After(l.until) {
				delete(s.nodes, id)
				s.revisions[s.cfg.Nodes[id]]++
			}
		}
	}
	if _, ok := s.nodes[n]; !ok {
		s.mu.Unlock()
		http.Error(w, "register again", 409)
		return
	}
	version := fmt.Sprintf("%d-%d", epoch, s.revisions[t])
	if s.shared != nil {
		version = s.shared.version(t)
	}
	if version == r.URL.Query().Get("since") {
		s.mu.Unlock()
		api.Reply(w, api.Graph{MaxSessionUploadBytes: s.uploadLimit, Version: version, Unchanged: true})
		return
	}
	g := api.Graph{MaxSessionUploadBytes: s.uploadLimit, Version: version, Sessions: map[string]api.Meta{}}
	var observations []api.Observation
	for owner, l := range s.nodes {
		if s.cfg.Nodes[owner] != t {
			continue
		}
		observations = append(observations, l.Observations...)
		for id, m := range l.Sessions {
			m.Readable = owner == n || slices.Contains(m.Readers, n)
			m.Retrieval = "daemon"
			m.Address = ""
			if m.Readable {
				m.Address = l.Address
			}
			g.Sessions[id] = m
		}
	}
	s.archives(g, n, t)
	s.mu.Unlock()
	discover(&g, observations)
	for id, m := range g.Sessions {
		m.Readers = nil
		g.Sessions[id] = m
	}
	for _, e := range s.cfg.Edges {
		_, a := g.Sessions[e[0]]
		_, b := g.Sessions[e[2]]
		if a && b {
			g.Edges = append(g.Edges, e)
		}
	}
	api.Reply(w, g)
}

var epoch = time.Now().UnixNano()

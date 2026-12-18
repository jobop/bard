package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var catalogFull = errors.New("archive catalog quota exceeded")

// The catalog stores references and evidence independently of live processes.
func (s *Registry) LoadCatalog() error {
	if s.cfg.MySQL != nil {
		return s.startCluster()
	}
	s.saved = map[string]archived{}
	if s.cfg.Catalog == "" {
		return nil
	}
	data, e := os.ReadFile(s.cfg.Catalog)
	if errors.Is(e, os.ErrNotExist) {
		return s.loadStreams()
	}
	if e != nil {
		return e
	}
	if json.Unmarshal(data, &s.saved) != nil || s.saved == nil {
		return fmt.Errorf("invalid archive catalog")
	}
	for _, row := range s.saved {
		if row.Meta.Version == "" {
			return fmt.Errorf("missing session metadata in catalog")
		}
		s.trackCatalog(row.Meta.ExpiresAt)
		if !row.Open {
			return fmt.Errorf("archive catalog auth mode mismatch")
		}
	}
	return s.loadStreams()
}
func save(path string, rows map[string]archived) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".catalog-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	err := json.NewEncoder(f).Encode(rows)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

var hostnameLabel = regexp.MustCompile(`^[a-zA-Z0-9_]([a-zA-Z0-9_-]{0,61}[a-zA-Z0-9_])?$`)

// Validate the HTTP authority and prefix after parsing the scheme. Never accept
// credentials or presigned URLs. The registry never dials the address.
func validStoreAddress(addr string) bool {
	if i := strings.IndexByte(addr, '/'); i >= 0 {
		if !api.ValidGatewayPath(addr[i:]) {
			return false
		}
		addr = addr[:i]
	}
	host, port, err := net.SplitHostPort(addr)
	number, e := strconv.ParseUint(port, 10, 16)
	if err != nil || e != nil || number == 0 || len(host) == 0 || len(host) > 254 || net.JoinHostPort(host, port) != addr {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for _, part := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !hostnameLabel.MatchString(part) {
			return false
		}
	}
	return true
}

// An explicit registry allowlist remains an optional deployment restriction.
func (s *Registry) acceptsArchive(namespace string, m api.Meta) bool {
	target := s.cfg.Archives[namespace]
	if (m.Retrieval == "" || m.Retrieval == "http") && strings.Contains(m.Address, "://") {
		u, err := api.HTTPBase(m.Address)
		if err != nil || !validStoreAddress(u.Host+u.Path) {
			return false
		}
		return len(s.cfg.Archives) == 0 || target == u.String() || target == u.Host+u.Path
	}
	if len(s.cfg.Archives) == 0 {
		switch m.Retrieval {
		case "", "http":
			return validStoreAddress(m.Address)
		case "s3":
			target = "s3"
		default:
			return false
		}
	}
	if target == "embedded" {
		return m.Retrieval == "embedded" && m.Address == target
	}
	if target == "s3" {
		digest, ok := strings.CutPrefix(m.Address, "s3:")
		return m.Retrieval == "s3" && ok && api.Version.MatchString(digest)
	}
	return target != "" && (m.Retrieval == "" || m.Retrieval == "http") && m.Address == target
}

// HTTP clients choose their own route to the same CAS backend. A URL is
// a publisher's access path, not the identity of the stored data.
func sameStorage(a, b api.Meta) bool {
	return a.Retrieval == b.Retrieval && (a.Retrieval == "http" || a.Address == b.Address)
}

// A retry must not change an existing S3 SDK revision's permissions or metadata.
func publicationConflict(m, old api.Meta) bool {
	if m.ConflictsWith(old) {
		return true
	}
	if !sameStorage(m, old) {
		return true
	}
	if m.Revision != old.Revision || (!m.S3Blob && !old.S3Blob) {
		return false
	}
	return m.S3Blob != old.S3Blob || m.Address != old.Address || m.Harness != old.Harness ||
		m.Description != old.Description || !maps.Equal(m.Metadata, old.Metadata) ||
		!slices.Equal(m.Readers, old.Readers) || m.Count != old.Count || m.Size != old.Size
}

func (s *Registry) publish(w http.ResponseWriter, r *http.Request, n, t string) {
	var p api.Publication
	if !api.Decode(w, r, &p) {
		return
	}
	if !s.acceptsArchive(t, p.Meta) || !api.ValidID(p.Session) || !strings.HasPrefix(p.Session, n+"/") || !p.Meta.Valid() {
		http.Error(w, "invalid publication", 400)
		return
	}
	if p.Meta.Size < 1 || p.Meta.Size > s.uploadLimit {
		http.Error(w, fmt.Sprintf("session upload size must be between 1 and %d bytes", s.uploadLimit), http.StatusRequestEntityTooLarge)
		return
	}
	now := time.Now().Unix()
	if p.Meta.StartedAt <= 0 {
		p.Meta.StartedAt = now
	}
	p.Meta.StartedAt = min(p.Meta.StartedAt, now)
	deadline := p.Meta.StartedAt + s.cfg.SessionTTLSeconds
	if p.Meta.ExpiresAt == 0 || p.Meta.ExpiresAt > deadline {
		p.Meta.ExpiresAt = deadline
	}
	if p.Meta.ExpiresAt <= p.Meta.StartedAt || p.Meta.Expired(now) {
		http.Error(w, "session expired", http.StatusGone)
		return
	}

	if p.Meta.Retrieval == "" {
		p.Meta.Retrieval = "http"
	}
	record, valid := s.retain(p, n, t)
	if !valid {
		http.Error(w, "invalid archive evidence", 400)
		return
	}
	// Never truncate the evidence chain to make an upload appear successful.
	if max := s.cfg.MaxArchiveEvidence; max > 0 && len(record.Evidence) > max {
		http.Error(w, "archive evidence quota exceeded", http.StatusInsufficientStorage)
		return
	}
	if s.shared != nil {
		s.commitSession(w, r, t+"/"+p.Session, record)
		return
	}
	s.write.Lock()
	defer s.write.Unlock()
	if s.saved == nil {
		s.mu.Lock()
		s.saved = map[string]archived{}
		s.mu.Unlock()
	}
	key := t + "/" + p.Session
	keepDeadline(&record, s.saved[key], now)
	if old, ok := s.saved[key]; ok && !old.Meta.Expired(now) && publicationConflict(record.Meta, old.Meta) {
		http.Error(w, "stale publication", 409)
		return
	}
	if s.cfg.Catalog == "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, exists := s.saved[key]; !exists && s.cfg.MaxArchivedSessions > 0 && len(s.saved) >= s.cfg.MaxArchivedSessions {
			removeExpired(s.saved, now)
			if len(s.saved) >= s.cfg.MaxArchivedSessions {
				http.Error(w, catalogFull.Error(), 507)
				return
			}
		}
		s.saved[key] = record
		s.trackCatalog(record.Meta.ExpiresAt)
		s.bump(t)
		api.Reply(w, true)
		return
	}
	next := maps.Clone(s.saved)
	removeExpired(next, now)
	if _, exists := next[t+"/"+p.Session]; !exists && s.cfg.MaxArchivedSessions > 0 && len(next) >= s.cfg.MaxArchivedSessions {
		http.Error(w, catalogFull.Error(), http.StatusInsufficientStorage)
		return
	}
	next[t+"/"+p.Session] = record
	if save(s.cfg.Catalog, next) != nil {
		http.Error(w, "catalog save failed", 500)
		return
	}
	s.mu.Lock()
	s.invalidateRemoved(s.saved, next)
	s.saved = next
	s.trackCatalog(record.Meta.ExpiresAt)
	s.bump(t)
	s.mu.Unlock()
	api.Reply(w, true)
}

type archiveInput struct {
	id     string
	record archived
}

// Capture references to immutable records while the registry is locked.
func (s *Registry) archiveRows(t string) []archiveInput {
	var rows []archiveInput
	for key, record := range s.saved {
		if id, ok := strings.CutPrefix(key, t+"/"); ok {
			rows = append(rows, archiveInput{id, record})
		}
	}
	return rows
}

func (s *Registry) archives(g *api.Graph, n, t string, events *[]api.Observation, rows []archiveInput, now int64) int64 {
	var lastExpired, next int64
	for _, row := range rows {
		id, record := row.id, row.record
		m := record.Meta
		owner, _, _ := strings.Cut(id, "/")
		if !s.accepts(owner, t) || !s.acceptsArchive(t, m) {
			continue
		}
		if m.Expired(now) {
			lastExpired = max(lastExpired, m.ExpiresAt)
			continue
		}
		s.restore(t, record, events)
		m.Readable = true
		g.Sessions[id] = m
	}
	// The archive may disappear before the file/SQL sweep changes the base
	// revision. Give conditional clients a distinct version during that gap.
	if lastExpired > 0 {
		g.Version = api.Digest([]byte(g.Version + "/expired/" + strconv.FormatInt(lastExpired, 10)))
	}
	return next
}

// Duplicate SDK publications cannot extend the original directory deadline.
// Native sources may explicitly participate in a new activation.
func keepDeadline(record *archived, old archived, now int64) {
	if m := old.Meta; m.Format == "session-json" && !m.Expired(now) && m.Revision == record.Meta.Revision && m.Version == record.Meta.Version {
		record.Meta.StartedAt = m.StartedAt
		record.Meta.ExpiresAt = min(m.ExpiresAt, record.Meta.ExpiresAt)
	}
}

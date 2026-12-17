package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var catalogFull = errors.New("archive catalog quota exceeded")

// Archive metadata survives node lease expiry. Never persist session bodies here.
func (s *Registry) LoadCatalog() error {
	if s.cfg.MySQL != nil {
		return s.startCluster()
	}
	s.saved = map[string]archived{}
	if len(s.cfg.Archives) == 0 {
		return nil
	}
	if s.cfg.Catalog == "" {
		return fmt.Errorf("archive catalog path required")
	}
	data, e := os.ReadFile(s.cfg.Catalog)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if json.Unmarshal(data, &s.saved) != nil || s.saved == nil {
		return fmt.Errorf("invalid archive catalog")
	}
	for _, row := range s.saved {
		if row.Open != s.cfg.Auth.None() {
			return fmt.Errorf("archive catalog auth mode mismatch")
		}
	}
	return nil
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

// A namespace pins its HTTP service or opts into locally configured S3 clients.
// The registry never resolves an object endpoint or handles cloud credentials.
func (s *Registry) acceptsArchive(namespace string, m api.Meta) bool {
	target := s.cfg.Archives[namespace]
	if target == "s3" {
		digest, ok := strings.CutPrefix(m.Address, "s3:")
		return m.Retrieval == "s3" && ok && api.Version.MatchString(digest)
	}
	return target != "" && (m.Retrieval == "" || m.Retrieval == "http") && m.Address == target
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
	p.Meta.ExpiresAt = p.Meta.StartedAt + s.cfg.RetentionSeconds
	if p.Meta.Expired(now) {
		http.Error(w, "session expired", http.StatusGone)
		return
	}
	p.Meta.LiveAddress = ""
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
		s.shared.put(w, r, "archives/"+t+"/"+p.Session, record)
		return
	}
	s.write.Lock()
	defer s.write.Unlock()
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
		if live, ok := g.Sessions[id]; ok && (live.StartedAt > m.StartedAt || !maps.Equal(live.Metadata, m.Metadata) || live.Description != m.Description || live.Version != m.Version || live.Provider != m.Provider || live.HarnessVersion != m.HarnessVersion || live.Format != m.Format || !slices.Equal(live.Readers, m.Readers)) {
			continue
		}
		s.restore(t, record, events)
		m.Readable = n == "" || s.cfg.Auth.None() || n == owner || slices.Contains(m.Readers, n)
		m.LiveAddress = ""
		// Only include the independently authorized live copy of this exact snapshot.
		if live, ok := g.Sessions[id]; ok && live.Harness == m.Harness && live.Retrieval == "daemon" {
			// The fallback can expire before the archive. Track this boundary
			// for every viewer so the namespace-wide window is independent of ACLs.
			if live.Expired(now) {
				lastExpired = max(lastExpired, live.ExpiresAt)
			} else {
				if live.ExpiresAt > 0 && (next == 0 || live.ExpiresAt < next) {
					next = live.ExpiresAt
				}
				if live.Readable && m.Readable {
					m.LiveAddress = live.Address
				}
			}
		}
		if !m.Readable {
			m.Address = ""
		}
		g.Sessions[id] = m
	}
	// The archive may disappear before the file/SQL sweep changes the base
	// revision. Give conditional clients a distinct version during that gap.
	if lastExpired > 0 {
		g.Version = api.Digest([]byte(g.Version + "/expired/" + strconv.FormatInt(lastExpired, 10)))
	}
	return next
}

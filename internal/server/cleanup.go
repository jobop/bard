package server

import (
	"context"
	"log"
	"maps"
	"strings"
	"time"
)

func removeExpired(rows map[string]archived, now int64) {
	maps.DeleteFunc(rows, func(_ string, row archived) bool { return row.Meta.Expired(now) })
}

// Use a process-wide sequence per registry so that deleting a namespace cannot
// make an old conditional request match a new incarnation of the same name.
func (s *Registry) bump(namespace string) {
	delete(s.routes, namespace)
	s.serial++
	s.revisions[namespace] = s.serial
}

// The caller holds mu. A builder in flight checks the generation before caching.
func (s *Registry) pruneNamespaces() {
	active := make(map[string]bool)
	for id := range s.nodes {
		t, _, _ := strings.Cut(id, "/")
		active[t] = true
	}
	for id := range s.saved {
		t, _, _ := strings.Cut(id, "/")
		active[t] = true
	}
	for t := range s.revisions {
		if !active[t] {
			delete(s.revisions, t)
		}
	}
	for t := range s.ages {
		if !active[t] {
			delete(s.ages, t)
		}
	}
	if c := s.shared; c != nil {
		for t := range c.mods {
			if !active[t] {
				delete(c.mods, t)
			}
		}
		for t := range c.versions {
			if !active[t] {
				delete(c.versions, t)
			}
		}
	}
	for k, e := range s.responses.views {
		if !active[k.namespace] {
			s.responses.remove(e)
		}
	}
}

func (s *Registry) invalidateRemoved(before, after map[string]archived) {
	for id := range before {
		if _, ok := after[id]; !ok {
			namespace, _, _ := strings.Cut(id, "/")
			s.bump(namespace)
		}
	}
}

// The SQL follower expires rows via its existing revision transaction.
// The file-backed catalog uses the same write serialization as publication.
func (s *Registry) SweepCatalog(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if s.shared == nil && s.cfg.Catalog != "" {
			if err := s.collect(time.Now().Unix()); err != nil {
				log.Printf("catalog cleanup: %v", err)
			}
		}
		s.mu.Lock()
		s.expireLeases(time.Now())
		s.pruneNamespaces()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Registry) collect(now int64) error {
	s.write.Lock()
	defer s.write.Unlock()
	next := maps.Clone(s.saved)
	removeExpired(next, now)
	if len(next) == len(s.saved) {
		return nil
	}
	if err := save(s.cfg.Catalog, next); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateRemoved(s.saved, next)
	s.saved = next
	s.pruneNamespaces()
	return nil
}

package server

import (
	"log"
	"maps"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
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

// A dispatch may arrive at a different replica just before its caller's
// open expires. Keep the original open as an internal join witness for at
// most one additional call lifetime. Its own visibility deadline is unchanged.
func streamDeadline(reg api.Registration, now time.Time, calls, sessions int64, direct bool) time.Time {
	end := streamExpiry(reg, now, calls, sessions)
	if direct && len(reg.Observations) == 1 && reg.Observations[0].Kind == "open" {
		end = end.Add(time.Duration(calls) * time.Second)
	}
	return end
}

// Replay must not extend the lifetime of an existing event stream. A
// registration containing synthetic session rows retains their own deadlines.
func streamExpiry(reg api.Registration, now time.Time, calls, sessions int64) time.Time {
	if calls == 0 {
		calls = sessions
	}
	var deadline int64
	for _, e := range reg.Observations {
		if e.RecordedAt > 0 {
			deadline = max(deadline, min(now.Unix(), e.RecordedAt)+calls)
		}
	}
	for _, m := range reg.Sessions {
		deadline = max(deadline, m.ExpiresAt)
	}
	if deadline == 0 {
		return now.Add(time.Duration(calls) * time.Second)
	}
	return time.Unix(deadline, 0)
}

// Caller holds mu, or is loading the initial catalog.
func (s *Registry) trackCatalog(at int64) {
	if at > 0 && (s.catalogDue == 0 || at < s.catalogDue) {
		s.catalogDue = at
	}
}

func (s *Registry) reclaim(now time.Time) {
	s.mu.Lock()
	s.expireLeases(now)
	if s.shared != nil {
		if now.Unix() > s.lastGC {
			s.lastGC = now.Unix()
			select {
			case s.shared.gc <- struct{}{}:
			default:
			}
		}
		s.mu.Unlock()
		return
	}
	sweep := s.streams != nil && now.Unix() > s.lastGC
	if sweep {
		s.lastGC = now.Unix()
	}
	due := s.catalogDue > 0 && s.catalogDue <= now.Unix()
	s.mu.Unlock()
	if sweep {
		if _, err := s.streams.Exec("DELETE FROM streams WHERE until_us<=?", now.UnixMicro()); err != nil {
			log.Printf("stream cleanup: %v", err)
		}
	}
	if due {
		if err := s.collect(now.Unix()); err != nil {
			log.Printf("catalog cleanup: %v", err)
		}
	}
}

func (s *Registry) collect(now int64) error {
	s.write.Lock()
	defer s.write.Unlock()
	next := maps.Clone(s.saved)
	removeExpired(next, now)
	if len(next) != len(s.saved) && s.cfg.Catalog != "" {
		if err := save(s.cfg.Catalog, next); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateRemoved(s.saved, next)
	s.saved = next
	s.catalogDue = 0
	for _, row := range next {
		s.trackCatalog(row.Meta.ExpiresAt)
	}
	s.pruneNamespaces()
	return nil
}

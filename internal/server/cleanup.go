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
func invalidateRemoved(before, after map[string]archived, revisions map[string]uint64) {
	for id := range before {
		if _, ok := after[id]; !ok {
			topic, _, _ := strings.Cut(id, "/")
			revisions[topic]++
		}
	}
}

// The SQL follower expires rows via its existing revision transaction.
// The file-backed catalog uses the same write serialization as publication.
func (s *Registry) SweepCatalog(ctx context.Context) {
	if s.shared != nil || s.cfg.Catalog == "" {
		return
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := s.collect(time.Now().Unix()); err != nil {
			log.Printf("catalog cleanup: %v", err)
		}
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
	invalidateRemoved(s.saved, next, s.revisions)
	s.saved = next
	return nil
}

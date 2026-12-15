package daemon

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/provider"
	"log"
	"maps"
	"os"
	"slices"
	"sync"
	"time"
)

type snapshot struct {
	auto *automatic
	meta api.Meta
	data []byte
	info os.FileInfo
}
type library struct {
	sync.RWMutex
	starts map[string]int64
	ttl    int64
	items  map[string]*snapshot
	cfg    api.Config
}

func (l *library) refresh() bool {
	changed := false
	for alias, s := range l.cfg.Sessions {
		id := l.cfg.Node + "/" + alias
		l.RLock()
		old := l.items[id]
		blocked := l.expired(id)
		l.RUnlock()
		if blocked {
			continue
		}
		info, err := os.Stat(s.Path)
		if err == nil && old != nil && os.SameFile(info, old.info) && info.Size() == old.info.Size() && info.ModTime() == old.info.ModTime() {
			continue
		}
		var data []byte
		var meta api.Meta
		if err == nil {
			data, meta, err = provider.File(s)
		}
		if err != nil {
			log.Printf("cannot load %s: %v", id, err)
			if old != nil {
				l.Lock()
				delete(l.items, id)
				l.Unlock()
				changed = true
			}
			continue
		}

		next := &snapshot{meta: meta, data: data, info: info}
		l.Lock()
		if old != nil && old.meta.Version == meta.Version {
			old.info = info
		} else {
			l.items[id] = next
			changed = true
		}
		l.Unlock()
	}
	return changed
}
func (l *library) catalog() map[string]api.Meta {
	l.RLock()
	defer l.RUnlock()
	out := map[string]api.Meta{}
	for id, item := range l.items {
		if !l.expired(id) {
			out[id] = l.stamp(id, item.meta)
		}
	}
	return out
}
func (l *library) read(node string, q api.Query) (*snapshot, error) {
	l.RLock()
	defer l.RUnlock()
	s := l.items[q.Session]
	if s == nil || l.expired(q.Session) || !l.cfg.Auth.None() && node != l.cfg.Node && !slices.Contains(s.meta.Readers, node) {
		return nil, fmt.Errorf("access denied")
	}
	if q.Version != "" && q.Version != s.meta.Version {
		return nil, fmt.Errorf("stale version")
	}
	out := *s
	out.meta = l.stamp(q.Session, out.meta)
	return &out, nil
}

// Call with the library lock held. Starts are immutable between refreshes.
func (l *library) stamp(id string, m api.Meta) api.Meta {
	if at := l.starts[id]; at > 0 && l.ttl > 0 {
		m.StartedAt = at
		m.ExpiresAt = at + l.ttl
	}
	return m
}
func (l *library) expired(id string) bool {
	return l.stamp(id, api.Meta{}).Expired(time.Now().Unix())
}
func (l *library) setLeases(starts map[string]int64, ttl int64) bool {
	l.Lock()
	defer l.Unlock()
	changed := !maps.Equal(l.starts, starts) || l.ttl != ttl
	l.starts, l.ttl = starts, ttl
	for id, s := range l.items {
		if l.expired(id) || (s.auto != nil && starts[id] == 0) {
			delete(l.items, id)
			changed = true
		}
	}
	return changed
}

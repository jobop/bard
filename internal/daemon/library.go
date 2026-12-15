package daemon

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/provider"
	"log"
	"os"
	"slices"
	"sync"
)

type snapshot struct {
	auto *automatic
	meta api.Meta
	data []byte
	info os.FileInfo
}
type library struct {
	sync.RWMutex
	items map[string]*snapshot
	cfg   api.Config
}

func (l *library) refresh() bool {
	changed := false
	for alias, s := range l.cfg.Sessions {
		id := l.cfg.Node + "/" + alias
		l.RLock()
		old := l.items[id]
		l.RUnlock()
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
		out[id] = item.meta
	}
	return out
}
func (l *library) read(node string, q api.Query) (*snapshot, error) {
	l.RLock()
	defer l.RUnlock()
	s := l.items[q.Session]
	if s == nil || !l.cfg.Auth.None() && node != l.cfg.Node && !slices.Contains(s.meta.Readers, node) {
		return nil, fmt.Errorf("access denied")
	}
	if q.Version != "" && q.Version != s.meta.Version {
		return nil, fmt.Errorf("stale version")
	}
	return s, nil
}

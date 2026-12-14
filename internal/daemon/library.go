package daemon

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/provider"
	"log"
	"os"
	"slices"
	"sync"
	"time"
)

type snapshot struct {
	meta    api.Meta
	records []api.Record
	info    os.FileInfo
	prior   *snapshot
	expiry  time.Time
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
		l.Lock()
		old := l.items[id]
		if old != nil && time.Now().After(old.expiry) {
			old.prior = nil
		}
		l.Unlock()
		info, err := os.Stat(s.Path)
		if err == nil && old != nil && os.SameFile(info, old.info) && info.Size() == old.info.Size() && info.ModTime() == old.info.ModTime() {
			continue
		}
		var rows []api.Record
		if err == nil {
			rows, err = provider.Load(s)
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
		meta := api.Meta{Provider: s.Provider, Version: api.Hash(rows), Count: len(rows), Readers: s.Readers}
		next := &snapshot{meta: meta, records: rows, info: info}
		l.Lock()
		if old != nil && old.meta.Version == meta.Version {
			old.info = info
		} else {
			if old != nil {
				old.prior = nil
				next.prior = old
				next.expiry = time.Now().Add(time.Minute)
			}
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
func (l *library) read(node string, q api.Query) (api.Page, error) {
	l.RLock()
	defer l.RUnlock()
	s := l.items[q.Session]
	if s == nil || node != l.cfg.Node && !slices.Contains(s.meta.Readers, node) {
		return api.Page{}, fmt.Errorf("access denied")
	}
	if q.Version != s.meta.Version {
		if time.Now().After(s.expiry) || s.prior == nil || q.Version != s.prior.meta.Version {
			return api.Page{}, fmt.Errorf("stale version")
		}
		s = s.prior
	}
	if q.Size < 1 || q.Size > 16 || q.Start < 0 || q.Start > len(s.records) {
		return api.Page{}, fmt.Errorf("invalid page")
	}
	end := min(q.Start+q.Size, len(s.records))
	p := api.Page{Session: q.Session, Version: q.Version, Records: s.records[q.Start:end]}
	if end < len(s.records) {
		p.Next = &end
	}
	return p, nil
}

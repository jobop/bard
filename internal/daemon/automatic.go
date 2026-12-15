package daemon

import (
	"fmt"
	"os"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"github.com/jobop/bard/internal/harness"
	"github.com/jobop/bard/internal/provider"
)

type automatic struct {
	binding discovery.Binding
	source  api.Source
	path    string
	sidecar os.FileInfo
}

func (a *automatic) read() ([]byte, api.Meta, error) {
	return provider.Automatic(a.binding.Harness, a.binding.NativeID, a.path, a.source)
}

func sameFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime()
}

func (l *library) refreshAuto(bindings []discovery.Binding) bool {
	// Resolve all previously unknown directory-backed IDs in one walk per harness.
	missing := map[string][]string{}
	l.RLock()
	for _, b := range bindings {
		if l.items[b.Session] == nil && !l.expired(b.Session) {
			missing[b.Harness] = append(missing[b.Harness], b.NativeID)
		}
	}
	l.RUnlock()
	paths := map[string]map[string]string{}
	for name, ids := range missing {
		if h, ok := harness.Lookup(name); ok {
			if batch, ok := h.Store.(harness.BatchLocator); ok {
				paths[name] = batch.LocateMany(l.cfg.AutoPublish[name].Path, ids)
			}
		}
	}
	active := make(map[string]bool, len(bindings))
	changed := false
	for _, b := range bindings {
		id := b.Session
		a := automatic{binding: b, source: l.cfg.AutoPublish[b.Harness]}
		l.RLock()
		old := l.items[id]
		blocked := l.expired(id)
		l.RUnlock()
		if blocked {
			continue
		}
		if old != nil && old.auto == nil {
			continue
		}
		if old != nil {
			a.path = old.auto.path
		} else if found, batched := paths[b.Harness]; batched {
			a.path = found[b.NativeID]
			if a.path == "" {
				continue
			}
		} else {
			path, err := provider.Locate(b.Harness, b.NativeID, a.source)
			if err != nil {
				continue
			}
			a.path = path
		}
		info, err := os.Lstat(a.path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		adapter, ok := harness.Lookup(b.Harness)
		if !ok {
			continue
		}
		if sidecar := adapter.Store.Sidecar(a.path); sidecar != "" {
			a.sidecar, _ = os.Stat(sidecar)
		}
		if old != nil && sameFile(info, old.info) && sameFile(a.sidecar, old.auto.sidecar) {
			active[id] = true
			continue
		}
		_, meta, err := a.read()
		if err != nil {
			continue
		}
		active[id] = true
		next := &snapshot{meta: meta, auto: &a, info: info}
		if old == nil || old.meta.Version != meta.Version {
			changed = true
		}
		l.Lock()
		l.items[id] = next
		l.Unlock()
	}
	l.Lock()
	defer l.Unlock()
	for id, s := range l.items {
		if s.auto != nil && !active[id] {
			delete(l.items, id)
			changed = true
		}
	}
	return changed
}

// Refresh a missed invocation once per short window, shared by concurrent readers.
func (d *Daemon) current(q api.Query) (api.Graph, error) {
	g, err := d.activation(q)
	if err == nil {
		out, e := upstream(g, q, d.lib.cfg.Node)
		if e == nil || q.Invocation == "" {
			return out, e
		}
	}
	if q.Invocation == "" || d.control == nil {
		return api.Graph{}, fmt.Errorf("topology not yet synchronized")
	}
	d.missMu.Lock()
	if time.Since(d.lastMiss) > time.Second {
		if d.syncMu.TryLock() {
			d.syncLocked()
			d.syncMu.Unlock()
		}
		d.lastMiss = time.Now()
	}
	d.missMu.Unlock()
	g, err = d.activation(q)
	if err != nil {
		return api.Graph{}, err
	}
	return upstream(g, q, d.lib.cfg.Node)
}

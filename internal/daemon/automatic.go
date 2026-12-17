package daemon

import (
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
		if h, ok := l.cfg.AutoPublish[name].Adapter(name); ok {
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
		adapter, ok := a.source.Adapter(b.Harness)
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

const missInterval = time.Second

// One registry refresh per second, shared by all cache misses. Never wait
// on a slow registry while holding the miss lock.
func (d *Daemon) refreshMiss() <-chan struct{} {
	d.missMu.Lock()
	defer d.missMu.Unlock()
	if d.missDone != nil || time.Since(d.lastMiss) < missInterval || !d.syncMu.TryLock() {
		return d.missDone
	}
	done := make(chan struct{})
	d.lastMiss, d.missDone = time.Now(), done
	go func() {
		d.syncLocked()
		d.syncMu.Unlock()
		d.missMu.Lock()
		close(done)
		d.missDone = nil
		d.missMu.Unlock()
	}()
	return done
}

func (d *Daemon) current(q api.Query) (api.Graph, error) {
	read := func() (api.Graph, error) {
		return d.activation(q)
	}
	out, err := read()
	if err == nil || q.Invocation == "" || d.control == nil {
		return out, err
	}

	// A Pi or other harness can query before its caller has confirmed a
	// cross-node shell dispatch. Only retry locally observed new activations.
	recent := d.Discovery != nil && d.Discovery.RecentOpen(q.Invocation)
	const budget = 2500 * time.Millisecond
	const lastProbe = budget - 150*time.Millisecond
	start := time.Now()
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	for {
		// Reserve the last rate-limited pull for a dispatch confirmed just
		// after the caller's two-second poll. Keep checking the local cache.
		elapsed := time.Since(start)
		if !recent || elapsed < lastProbe-missInterval || elapsed >= lastProbe {
			if done := d.refreshMiss(); done != nil {
				select {
				case <-done:
				case <-deadline.C:
					return read()
				}
			}
		}
		out, err = read()
		if err == nil || !recent {
			return out, err
		}
		d.mu.Lock()
		failed := d.failed
		d.mu.Unlock()
		if failed {
			return out, err
		}
		pause := 100 * time.Millisecond
		if remaining := lastProbe - time.Since(start); remaining > 0 {
			pause = min(pause, remaining)
		}
		select {
		case <-deadline.C:
			return read()
		case <-time.After(pause):
		}
	}
}

package daemon

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/jobop/bard/internal/api"
)

type archiveState struct {
	pending, confirmed, evidence string
	receipt                      api.StoreReceipt
	retry                        time.Time
	start                        int64
	rejectedLimit                int
}

func (d *Daemon) archiveLoop() {
	states := map[string]*archiveState{}
	var epoch uint64
	var next time.Time
	for now := range time.Tick(350 * time.Millisecond) {
		dirty := d.archiveDirty.Swap(false)
		if current := d.resync.Load(); current != epoch {
			for _, state := range states {
				state.evidence = ""
			}
			epoch = current
		} else if !dirty && (next.IsZero() || now.Before(next)) {
			continue
		}
		next = d.archivePass(states)
	}
}

// Publish independently of observation delivery and topology polling.
// Wake on a change, the first due retry, or a call expiring without a new graph.
func (d *Daemon) archivePass(states map[string]*archiveState) time.Time {
	g, err := d.localCalls()
	if err != nil || g.Stale {
		return time.Now().Add(3 * time.Second)
	}
	var next time.Time
	wake := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	type source struct {
		version string
		start   int64
	}
	d.lib.RLock()
	pending := make(map[string]source, len(d.lib.items))
	for id, s := range d.lib.items {
		if !d.lib.expired(id) {
			pending[id] = source{s.meta.Version, d.lib.starts[id]}
		}
	}
	d.lib.RUnlock()
	for id := range states {
		if pending[id].version == "" {
			delete(states, id)
		}
	}
	if len(pending) == 0 {
		return next
	}
	// A remote dispatch may be confirmed after the child's first upload.
	// Group the same participants as Invocation.Involves in one pass.
	calls := map[string]map[string]api.Invocation{}
	for key, c := range g.Calls {
		add := func(id string) {
			if pending[id].version == "" {
				return
			}
			if calls[id] == nil {
				calls[id] = map[string]api.Invocation{}
			}
			calls[id][key] = c
		}
		add(c.Callee)
		add(c.Caller)
		for _, id := range c.Prior {
			add(id)
		}
		for _, id := range c.Sources {
			add(id)
		}
		if c.ExpiresAt > 0 {
			wake(time.Unix(c.ExpiresAt, 0))
		}
	}
	evidence := d.Discovery.EvidenceLookup()
	empty := map[string]api.Invocation{}
	for id, item := range pending {
		v := item.version
		s := states[id]
		if s == nil || s.start != item.start {
			s = &archiveState{start: item.start}
			states[id] = s
		}
		if s.pending != v {
			s.pending = v
			s.retry = time.Time{}
			s.rejectedLimit = 0
		}
		// Retrying the same oversized body cannot help until the policy changes.
		if s.rejectedLimit > 0 && s.rejectedLimit == g.MaxSessionUploadBytes {
			continue
		}
		s.rejectedLimit = 0
		if time.Now().Before(s.retry) {
			wake(s.retry)
			continue
		}
		s.retry = time.Time{}
		events := evidence(id)
		related := calls[id]
		if related == nil {
			related = empty
		}
		b, _ := json.Marshal(struct {
			Events []api.Observation
			Calls  map[string]api.Invocation
		}{events, related})
		digest := api.Digest(b)
		if s.confirmed == v && s.evidence == digest {
			continue
		}
		lock := d.uploadLock(id)
		lock.Lock()
		pub, err := d.uploadLocked(context.Background(), id, s.receipt, events)
		lock.Unlock()
		if err != nil {
			s.confirmed = ""
			s.receipt = api.StoreReceipt{} // A manual upload may have superseded it.
			log.Printf("auto archive %s: %v", id, err)
			if e, ok := err.(*api.HTTPError); ok && e.Status == 413 {
				s.rejectedLimit = g.MaxSessionUploadBytes
				continue
			}
			s.retry = time.Now().Add(3 * time.Second)
			wake(s.retry)
			continue
		}
		s.receipt = pub.Meta.StoreReceipt()
		s.confirmed = pub.Meta.Version
		s.evidence = digest
	}
	return next
}

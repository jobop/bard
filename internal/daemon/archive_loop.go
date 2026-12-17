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
	retry                        time.Time
	start                        int64
}

func (d *Daemon) archiveLoop() {
	states := map[string]*archiveState{}
	var epoch uint64
	for range time.Tick(350 * time.Millisecond) {
		if current := d.resync.Load(); current != epoch {
			for _, state := range states {
				state.evidence = ""
			}
			epoch = current
		}
		d.archivePass(states)
	}
}

// Publish independently of observation delivery and topology polling.
func (d *Daemon) archivePass(states map[string]*archiveState) {
	g, err := d.localCalls()
	if err != nil || g.Stale {
		return
	}
	d.lib.RLock()
	pending := map[string]string{}
	starts := map[string]int64{}
	for id, s := range d.lib.items {
		if !d.lib.expired(id) {
			starts[id] = d.lib.starts[id]
			pending[id] = s.meta.Version
		}
	}
	d.lib.RUnlock()
	for id := range states {
		if pending[id] == "" {
			delete(states, id)
		}
	}
	for id, v := range pending {
		s := states[id]
		if s == nil || s.start != starts[id] {
			s = &archiveState{start: starts[id]}
			states[id] = s
		}
		if s.pending != v {
			s.pending = v
			s.retry = time.Time{}
		}
		if time.Now().Before(s.retry) {
			continue
		}
		// A remote dispatch may be confirmed after the child's first upload.
		// Track relevant calls only; publication itself changes the graph version.
		calls := map[string]api.Invocation{}
		for key, c := range g.Calls {
			if c.Involves(id) {
				calls[key] = c
			}
		}
		b, _ := json.Marshal(struct {
			Events []api.Observation
			Calls  map[string]api.Invocation
		}{d.Discovery.Evidence(id), calls})
		digest := api.Digest(b)
		if s.confirmed == v && s.evidence == digest {
			continue
		}
		lock := d.uploadLock(id)
		lock.Lock()
		pub, err := d.uploadLocked(context.Background(), id, s.confirmed)
		lock.Unlock()
		if err != nil {
			s.retry = time.Now().Add(3 * time.Second)
			log.Printf("auto archive %s: %v", id, err)
			continue
		}
		s.confirmed = pub.Meta.Version
		s.evidence = digest
	}
}

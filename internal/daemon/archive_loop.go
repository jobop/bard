package daemon

import (
	"encoding/json"
	"github.com/jobop/bard/internal/api"
	"log"
	"time"
)

type archiveState struct {
	pending, confirmed, evidence string
	retry                        time.Time
}

func (d *Daemon) archiveLoop() {
	states := map[string]*archiveState{}
	for range time.Tick(time.Second) {
		d.archivePass(states)
	}
}

// Wait for a stable snapshot. Archive I/O must never block the registry lease.
func (d *Daemon) archivePass(states map[string]*archiveState) {
	g, err := d.topology()
	if err != nil || g.Stale {
		return
	}
	d.lib.RLock()
	pending := map[string]string{}
	for id, s := range d.lib.items {
		if s.auto != nil && s.auto.source.AutoArchive {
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
		if s == nil {
			s = &archiveState{}
			states[id] = s
		}
		if s.pending != v {
			s.pending = v
			s.retry = time.Time{}
			continue
		}
		if time.Now().Before(s.retry) {
			continue
		}
		b, _ := json.Marshal(d.Discovery.Evidence(id))
		digest := api.Digest(b)
		if s.confirmed == v && s.evidence == digest {
			continue
		}
		d.uploadMu.Lock()
		pub, err := d.uploadLocked(id, s.confirmed)
		d.uploadMu.Unlock()
		if err != nil {
			s.retry = time.Now().Add(15 * time.Second)
			log.Printf("auto archive %s: %v", id, err)
			continue
		}
		s.confirmed = pub.Meta.Version
		s.evidence = digest
	}
}

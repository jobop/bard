package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Takeover is explicit and rare. Only the original publisher may rehydrate its
// own stream. The request cannot select arbitrary readers, clocks, or events.
func (s *Registry) recoverSDK(w http.ResponseWriter, r *http.Request, n, t string) {
	var q api.Recovery
	if !api.Decode(w, r, &q) {
		return
	}
	if !q.Valid(n) {
		http.Error(w, "invalid recovery request", 403)
		return
	}
	if s.shared != nil && !s.shared.synced() {
		http.Error(w, "registry not synchronized", 503)
		return
	}
	now := time.Now()
	prefix := t + "/" + n
	var streams [][]api.Observation
	s.mu.Lock()
	for key, l := range s.nodes {
		if (key == prefix || strings.HasPrefix(key, prefix+"/")) && l.until.After(now) {
			streams = append(streams, l.Observations)
		}
	}
	if saved, ok := s.saved[t+"/"+q.Session]; ok && !saved.Meta.Expired(now.Unix()) && s.acceptsArchive(t, saved.Meta) {
		streams = append(streams, saved.Evidence)
	}
	s.mu.Unlock()
	trace, _, _ := strings.Cut(q.Anchor, "/")
	var rows []api.Observation
	for _, events := range streams {
		for _, e := range events {
			if e.Trace == trace && e.Session == q.Session && e.Harness == q.Harness {
				if len(rows) >= 4*api.MaxObservations {
					http.Error(w, "too many recovery candidates", 413)
					return
				}
				rows = append(rows, e)
			}
		}
	}
	selected, err := q.Select(rows, now.Unix()-s.cfg.CallTTLSeconds)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	api.Reply(w, selected)
}

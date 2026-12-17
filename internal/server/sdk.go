package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

var errTooManyCandidates = errors.New("too many recovery candidates")

func recoveryError(w http.ResponseWriter, err error) {
	status := http.StatusConflict
	if errors.Is(err, errTooManyCandidates) {
		status = http.StatusRequestEntityTooLarge
	}
	http.Error(w, err.Error(), status)
}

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
	selected, err := s.activationRows(n, t, q)
	if err != nil {
		recoveryError(w, err)
		return
	}
	api.Reply(w, selected)
}

func (s *Registry) activationRows(n, t string, q api.Recovery) ([]api.Observation, error) {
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
					return nil, errTooManyCandidates
				}
				rows = append(rows, e)
			}
		}
	}
	return q.Select(rows, now.Unix()-s.cfg.CallTTLSeconds)
}

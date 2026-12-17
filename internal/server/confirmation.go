package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Prove recoverability without consulting any live leases. Only the owner
// receives a boolean, never the unfiltered graph or other sessions' metadata.
func (s *Registry) archiveCheck(w http.ResponseWriter, r *http.Request, n, t string) {
	var check api.ArchiveCheck
	if !api.Decode(w, r, &check) {
		return
	}
	if !api.ValidID(check.Session) || !strings.HasPrefix(check.Session, n+"/") || !api.Version.MatchString(check.Version) ||
		len(check.Calls) > api.MaxObservations || check.SnapshotOnly != (len(check.Calls) == 0) {
		http.Error(w, "invalid archive check", 400)
		return
	}
	for key, c := range check.Calls {
		if !api.ValidCall(key) || !api.ValidID(c.Callee) || !c.Involves(check.Session) {
			http.Error(w, "invalid invocation", 400)
			return
		}
	}
	api.Reply(w, s.recoverable(n, t, check))
}

func (s *Registry) recoverable(n, t string, check api.ArchiveCheck) bool {
	g := api.Graph{Sessions: map[string]api.Meta{}}
	var events []api.Observation
	s.mu.Lock()
	row, ok := s.saved[t+"/"+check.Session]
	matches := ok && !row.Meta.Expired(time.Now().Unix()) && row.Meta.Version == check.Version && s.acceptsArchive(t, row.Meta)
	if matches && !check.SnapshotOnly {
		s.archives(&g, n, t, &events, s.archiveRows(t), time.Now().Unix())
	}
	s.mu.Unlock()
	if !matches || check.SnapshotOnly {
		return matches
	}
	joinCalls(&g, events, s.cfg.CallTTLSeconds)
	g, _ = g.Active(time.Now().Unix())
	for key, want := range check.Calls {
		if !g.Calls[key].Covers(want) {
			return false
		}
	}
	return true
}

package server

import (
	"encoding/json"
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

// A single query sees one committed directory snapshot. The visible view
// also contains unacknowledged publications and their invocation evidence.
func (s *Registry) confirmationRows(t string, check api.ArchiveCheck) (archived, []archiveInput, bool) {
	if s.shared == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		row, ok := s.saved[t+"/"+check.Session]
		if !ok || check.SnapshotOnly {
			return row, nil, ok
		}
		return row, s.archiveRows(t), true
	}
	prefix := "archives/" + t + "/"
	clause, arg := "directory WHERE k GLOB ?", prefix+"*"
	if check.SnapshotOnly {
		clause, arg = "directory WHERE k=?", prefix+check.Session
	}
	records, err := readLocal(s.shared.local, clause+" AND (until_us=0 OR until_us>?)", 0, arg, time.Now().UnixMicro())
	if err != nil {
		return archived{}, nil, false
	}
	var target archived
	var found bool
	rows := make([]archiveInput, 0, len(records))
	for _, r := range records {
		var row archived
		if json.Unmarshal(r.data, &row) != nil || !row.Open {
			return archived{}, nil, false
		}
		id := strings.TrimPrefix(r.key, prefix)
		if id == check.Session {
			target, found = row, true
		}
		rows = append(rows, archiveInput{id, row})
	}
	return target, rows, found
}

func (s *Registry) recoverable(n, t string, check api.ArchiveCheck) bool {
	row, rows, ok := s.confirmationRows(t, check)
	now := time.Now().Unix()
	matches := ok && !row.Meta.Expired(now) && row.Meta.Version == check.Version && s.acceptsArchive(t, row.Meta)
	if !matches || check.SnapshotOnly {
		return matches
	}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	var events []api.Observation
	s.archives(&g, n, t, &events, rows, now)
	joinCalls(&g, events, s.cfg.CallTTLSeconds)
	g, _ = g.Active(time.Now().Unix())
	for key, want := range check.Calls {
		if !g.Calls[key].Covers(want) {
			return false
		}
	}
	return true
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Commit each session independently through the durable replica outbox.
// Only admission of a new key under a global hard quota needs the SQL lock.
func (s *Registry) commitSession(w http.ResponseWriter, r *http.Request, id string, record archived) {
	c := s.shared
	s.write.Lock()
	s.mu.Lock()
	old, exists := s.saved[id]
	s.mu.Unlock()
	now := time.Now()
	active := exists && !old.Meta.Expired(now.Unix())
	admit := !active && c.maxArchivedSessions > 0
	if admit {
		// Admission is serialized by the SQL revision lock, not local writes.
		s.write.Unlock()
	} else {
		defer s.write.Unlock()
	}
	if active && publicationConflict(record.Meta, old.Meta) {
		http.Error(w, "stale publication", 409)
		return
	}
	keepDeadline(&record, old, now.Unix())
	record.Stamp = max(now.UnixMicro(), old.Stamp+1)
	key := "archives/" + id
	data, err := json.Marshal(record)
	if err != nil {
		http.Error(w, "invalid publication", 400)
		return
	}
	row := rowChange{key: key, data: data, until: time.Unix(record.Meta.ExpiresAt, 0).UnixMicro()}
	if admit {
		ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
		defer stop()
		_, err = c.commitBatch(ctx, []rowChange{row}, true)
		switch {
		case errors.Is(err, catalogFull):
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
		case errors.Is(err, stalePublication):
			http.Error(w, err.Error(), http.StatusConflict)
		case err != nil:
			http.Error(w, "shared store unavailable", http.StatusServiceUnavailable)
		default:
			api.Reply(w, true)
		}
		return
	}
	if c.pending.Load() >= int64(c.maxPending) {
		var ok bool
		if e := c.local.QueryRow("SELECT EXISTS(SELECT 1 FROM pending WHERE k=?)", key).Scan(&ok); e != nil || !ok {
			http.Error(w, "local registration backlog full", 507)
			return
		}
	}
	if !c.fenced.Load() {
		_, err = c.local.ExecContext(r.Context(), "INSERT INTO pending(k,rev,payload,until_us,queued) VALUES(?,0,?,?,?) ON CONFLICT(k) DO UPDATE SET payload=excluded.payload,until_us=excluded.until_us", key, data, row.until, time.Now().UnixNano())
		if err == nil && s.countPending(c.local) == nil && s.install([]rowChange{row}, false) == nil {
			select {
			case c.flush <- struct{}{}:
			default:
			}
			api.Reply(w, true)
			return
		}
	}
	http.Error(w, "session persistence failed", 503)
}

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

type localWrite struct {
	direct       bool
	ttl, callTTL int64
	base         int64
	id           string
	reg          api.Registration
	code         int
	msg          string
	done         chan struct{}
}

func (s *Registry) updateLocal(w http.ResponseWriter, r *http.Request, n, t string, reg api.Registration, base int64, result any) {
	c := s.shared
	req := &localWrite{direct: isEventKey(n), ttl: s.cfg.SessionTTLSeconds, callTTL: s.cfg.CallTTLSeconds, base: base, id: t + "/" + n, reg: reg, done: make(chan struct{})}
	if c.writes == nil {
		s.persistGroup([]*localWrite{req})
	} else {
		select {
		case c.writes <- req:
		default:
			http.Error(w, "local queue busy", 503)
			return
		}
		select {
		case <-req.done:
		case <-c.stopped:
			http.Error(w, "replica stopping", 503)
			return
		case <-r.Context().Done():
			return
		}
	}
	if req.code != 0 {
		http.Error(w, req.msg, req.code)
		return
	}
	api.Reply(w, result)
}

// Group already waiting requests without adding a timer to the low-load path.
// Each response waits for the group's durable commit and in-memory install.
func (s *Registry) writeLoop(ctx context.Context) {
	c := s.shared
	defer c.workers.Done()
	defer close(c.stopped)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case first := <-c.writes:
			group := []*localWrite{first}
			for range min(63, len(c.writes)) {
				group = append(group, <-c.writes)
			}
			s.persistGroup(group)
			for _, req := range group {
				close(req.done)
			}
		}
	}
}

func (q *localWrite) prepare(old lease, now time.Time) (rowChange, lease) {
	active := old.until.After(now)
	if q.base != 0 && (!active || old.Stamp != q.base) {
		q.code, q.msg = 409, api.MissingBase
		return rowChange{}, lease{}
	}
	reg := q.reg
	if reg.Stamp == 0 {
		reg.Stamp = now.UnixMicro()
	}
	if reg.Stamp < 0 || reg.Stamp > now.Add(time.Minute).UnixMicro() {
		q.code, q.msg = 400, "invalid registration timestamp"
		return rowChange{}, lease{}
	}
	if active && isEventKey(q.id) {
		if reg.Stamp >= old.Stamp {
			return rowChange{}, old
		}
	} else if active && reg.Stamp <= old.Stamp {
		a, _ := json.Marshal(reg)
		b, _ := json.Marshal(old.Registration)
		if !bytes.Equal(a, b) {
			q.code, q.msg = 409, "stale registration"
			return rowChange{}, lease{}
		}
	}
	if q.ttl == 0 {
		q.ttl = api.DefaultRetention
	}
	next := lease{Registration: reg, until: streamDeadline(reg, now, q.callTTL, q.ttl, q.direct)}
	row := rowChange{key: "nodes/" + q.id, until: next.until.UnixMicro()}
	row.data, _ = json.Marshal(reg)
	return row, next
}

func (s *Registry) persistGroup(group []*localWrite) {
	s.persistGroupWithClock(group, time.Now)
}

func (s *Registry) persistGroupWithClock(group []*localWrite, clock func() time.Time) {
	s.write.Lock()
	defer s.write.Unlock()
	c := s.shared
	committed := false
	defer func() {
		if !committed {
			for _, q := range group {
				if q.code == 0 {
					q.code, q.msg = 503, "local persistence failed"
				}
			}
		}
	}()
	tx, err := c.local.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	// Queue timestamps order work but are not unique. Count only inserts,
	// including when several requests for the same node share a clock tick.
	insert, err := tx.Prepare(`INSERT INTO pending(k,rev,payload,until_us,queued) VALUES(?,?,?,?,?)
        ON CONFLICT(k) DO NOTHING`)
	if err != nil {
		return
	}
	defer insert.Close()
	update, err := tx.Prepare(`UPDATE pending SET rev=?, payload=COALESCE(?,payload), until_us=? WHERE k=?`)
	if err != nil {
		return
	}
	defer update.Close()
	rows := make([]rowChange, 0, len(group))
	staged := make(map[string]lease, len(group))
	current := func(id string) lease {
		if l, ok := staged[id]; ok {
			return l
		}
		s.mu.Lock()
		l := s.nodes[id]
		s.mu.Unlock()
		return l
	}
	pending := c.pending.Load()
	for _, q := range group {
		now := clock()
		parts := q.split(now)
		var changes []rowChange
		updates := map[string]lease{}
		for i := range parts {
			part := &parts[i]
			old := current(part.id)
			row, next := part.prepare(old, now)
			if part.code != 0 {
				q.code, q.msg = part.code, part.msg
				break
			}
			if next.Stamp == old.Stamp && old.until.After(now) {
				continue
			}
			if part.id == q.id && !isEventKey(q.id) {
				row.report = q.reg.Observations
			}
			updates[part.id] = next
			changes = append(changes, row)
		}
		if q.code != 0 || len(changes) == 0 {
			continue
		}
		// A report and all of its new observations must fit together. An
		// update to an already queued key needs no additional space.
		if pending+int64(len(changes)) > int64(c.maxPending) {
			needed := pending
			for _, row := range changes {
				var exists bool
				if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pending WHERE k=?)", row.key).Scan(&exists); err != nil {
					return
				}
				if !exists {
					needed++
				}
				if needed > int64(c.maxPending) {
					q.code, q.msg = http.StatusInsufficientStorage, "local registration backlog full"
					break
				}
			}
			if q.code != 0 {
				continue
			}
		}
		for _, row := range changes {
			result, err := insert.Exec(row.key, row.rev, row.data, row.until, now.UnixNano())
			if err != nil {
				return
			}
			added, err := result.RowsAffected()
			if err != nil {
				return
			}
			if added == 0 {
				if _, err = update.Exec(row.rev, row.data, row.until, row.key); err != nil {
					return
				}
			} else {
				pending++
			}
		}
		for id, l := range updates {
			staged[id] = l
		}
		rows = append(rows, changes...)
	}
	if c.fenced.Load() || tx.Commit() != nil {
		return
	}
	c.pending.Store(pending)
	if err = s.install(rows, false); err != nil {
		return
	}
	committed = true
	if pending >= 64 && !c.readOnly.Load() {
		select {
		case c.flush <- struct{}{}:
		default:
		}
	}
}

// Only session descriptors use the publisher's replaceable registration.
// Observations survive a newer report, a producer restart or a replica switch.
func (q localWrite) split(now time.Time) []localWrite {
	if isEventKey(q.id) || len(q.reg.Observations) == 0 {
		return []localWrite{q}
	}
	events := q.reg.Observations
	q.reg.Observations = nil
	ns, stream, _ := strings.Cut(q.id, "/")
	owner := ns + "/" + sessionOwner(stream)
	parts := []localWrite{q}
	seen := map[string]int{}
	for _, e := range events {
		if e.RecordedAt == 0 || e.RecordedAt > now.Unix() {
			e.RecordedAt = now.Unix()
		}
		if e.RecordedAt <= now.Unix()-q.callTTL {
			continue
		}
		id, reg := eventRecord(owner, e)
		if i, ok := seen[id]; ok {
			if reg.Stamp < parts[i].reg.Stamp {
				parts[i].reg = reg
			}
			continue
		}
		seen[id] = len(parts)
		parts = append(parts, localWrite{id: id, reg: reg, ttl: q.ttl, callTTL: q.callTTL})
	}
	return parts
}

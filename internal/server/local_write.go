package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jobop/bard/internal/api"
)

type localWrite struct {
	base      int64
	id, stamp string
	renew     bool
	reg       api.Registration
	code      int
	msg       string
	done      chan struct{}
}

func (s *Registry) updateLocal(w http.ResponseWriter, r *http.Request, n, t string, reg api.Registration, base int64) {
	c := s.shared
	req := &localWrite{base: base, id: t + "/" + n, renew: r.URL.Path == "/renew", stamp: r.URL.Query().Get("stamp"), reg: reg, done: make(chan struct{})}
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
	api.Reply(w, true)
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

func (q *localWrite) prepare(old lease, now time.Time, full bool) (rowChange, lease) {
	active := old.until.After(now)
	if q.base != 0 && (!active || old.Stamp != q.base) {
		q.code, q.msg = 409, api.MissingBase
		return rowChange{}, lease{}
	}
	reg := q.reg
	if q.renew {
		if !active || q.stamp != "" && q.stamp != strconv.FormatInt(old.Stamp, 10) {
			q.code, q.msg = 409, "register again"
			return rowChange{}, lease{}
		}
		reg = old.Registration
	} else {
		if reg.Stamp == 0 {
			reg.Stamp = now.UnixMicro()
		}
		if reg.Stamp < 0 || reg.Stamp > now.Add(time.Minute).UnixMicro() {
			q.code, q.msg = 400, "invalid registration timestamp"
			return rowChange{}, lease{}
		}
		if active && reg.Stamp <= old.Stamp {
			a, _ := json.Marshal(reg)
			b, _ := json.Marshal(old.Registration)
			if !bytes.Equal(a, b) {
				q.code, q.msg = 409, "stale registration"
				return rowChange{}, lease{}
			}
		}
	}
	if !active && full {
		q.code, q.msg = http.StatusInsufficientStorage, "local registration backlog full"
		return rowChange{}, lease{}
	}
	next := lease{Registration: reg, until: now.Add(45 * time.Second)}
	row := rowChange{key: "nodes/" + q.id, until: next.until.UnixMicro()}
	if active && reg.Stamp == old.Stamp {
		row.beat = true
		row.rev = old.revision
		next.revision = old.revision
	} else {
		row.data, _ = json.Marshal(reg)
	}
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
	s.mu.Lock()
	for _, q := range group {
		staged[q.id] = s.nodes[q.id]
	}
	s.mu.Unlock()
	pending := c.pending.Load()
	for _, q := range group {
		now := clock()
		row, next := q.prepare(staged[q.id], now, pending >= int64(c.maxPending))
		if q.code != 0 {
			continue
		}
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
		staged[q.id] = next
		rows = append(rows, row)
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

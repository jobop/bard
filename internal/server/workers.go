package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"math/rand/v2"
	"time"
)

// Failures in one worker never stop the other lanes. Only a policy change
// invalidates the whole replica.
func (c *cluster) repeat(parent context.Context, name string, period time.Duration, wake <-chan struct{}, run func(context.Context) error) {
	defer c.workers.Done()
	var backoff time.Duration
	for parent.Err() == nil {
		ctx, cancel := context.WithTimeout(parent, 4*time.Second)
		err := run(ctx)
		cancel()
		if parent.Err() != nil {
			return
		}
		delay := period
		signal := wake
		if err != nil {
			if errors.Is(err, mismatch) {
				c.fence()
				log.Print(err)
				return
			}
			log.Printf("directory %s: %v", name, err)
			backoff = min(5*time.Second, max(time.Second, 2*backoff))
			delay = backoff/2 + rand.N(backoff/2)
			signal = nil
		} else {
			backoff = 0
			if wake != nil && !c.readOnly.Load() && c.pending.Load() >= 64 {
				delay = 5 * time.Millisecond
			}
		}
		select {
		case <-parent.Done():
			return
		case <-time.After(delay):
		case <-signal:
		}
	}
}

func (s *Registry) pushLoop(ctx context.Context) {
	c := s.shared
	c.repeat(ctx, "push", 100*time.Millisecond, c.flush, func(ctx context.Context) error {
		if c.readOnly.Load() {
			return nil
		}
		err := s.flushPending(ctx)
		c.writeFailed.Store(err != nil)
		return err
	})
}

// Cleanup is demand-driven and never puts the shared DB on the read path.
func (s *Registry) reclaimLoop(parent context.Context) {
	c := s.shared
	defer c.workers.Done()
	for {
		select {
		case <-parent.Done():
			return
		case <-c.gc:
		}
		if err := s.expireLocal(); err != nil {
			log.Printf("local expiry: %v", err)
		}
		if c.readOnly.Load() || c.fenced.Load() {
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 4*time.Second)
		var expired bool
		err := c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bard_directory WHERE cluster_id=? AND expires_at<=UTC_TIMESTAMP(6))`, c.name).Scan(&expired)
		if err == nil && expired {
			err = c.change(ctx, "", nil)
		}
		cancel()
		if errors.Is(err, mismatch) {
			c.fence()
			return
		}
		if err != nil && parent.Err() == nil {
			log.Printf("shared expiry: %v", err)
		}
	}
}

func (s *Registry) pullLoop(ctx context.Context) {
	c := s.shared
	full := true
	c.repeat(ctx, "pull", time.Second, nil, func(ctx context.Context) error {
		err := s.syncDirectory(ctx, full)
		if err != nil {
			c.healthy.Store(0)
			full = true
			return err
		}
		now := time.Now()
		c.healthy.Store(now.UnixNano())
		c.lastSuccess.Store(now.Unix())
		c.available.Store(true)
		full = false
		return nil
	})
}

func (s *Registry) syncDirectory(ctx context.Context, full bool) error {
	c := s.shared
	c.snapshot.Lock()
	defer c.snapshot.Unlock()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var head, beat int64
	var readOnly bool
	err = tx.QueryRowContext(ctx, `SELECT revision,lease_revision,@@global.read_only FROM bard_clusters
       WHERE cluster_id=? AND policy_generation=? AND policy_hash=?`, c.name, c.generation, c.policy).Scan(&head, &beat, &readOnly)
	if errors.Is(err, sql.ErrNoRows) {
		return mismatch
	}
	if err != nil {
		return err
	}
	c.readOnly.Store(readOnly)
	full = full || c.needsFullSync(head) || beat < c.leaseCursor
	audit := !full && time.Now().After(c.nextAudit)
	var delta []rowChange
	var repairs int
	if audit {
		delta, err = c.audit(ctx, tx)
		repairs = len(delta)
	} else if full || head != c.cursor || beat != c.leaseCursor {
		delta, err = c.changes(ctx, tx, full)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if full || len(delta) > 0 {
		if err = s.mergeDirectory(full, delta); err != nil {
			return err
		}
	}
	if full || audit {
		secs := s.cfg.MySQL.AuditSeconds
		if secs == 0 {
			secs = 60
		}
		c.nextAudit = time.Now().Add(time.Duration(secs) * time.Second)
		if audit {
			c.lastAudit.Store(time.Now().Unix())
			c.repairs.Add(int64(repairs))
		}
	}
	c.cursor, c.leaseCursor = head, beat
	c.appliedDirectory.Store(head)
	c.appliedLease.Store(beat)
	return nil
}

func (c *cluster) changes(ctx context.Context, tx *sql.Tx, full bool) ([]rowChange, error) {
	var delta []rowChange
	since := c.cursor
	if full {
		since = 0
	}
	sqlText := `SELECT entry_key,revision,payload,` + deadlineSQL + ` FROM bard_directory WHERE cluster_id=? AND revision>?`
	params := []any{c.name, since}
	if !full {
		sqlText += ` UNION ALL SELECT entry_key,revision,NULL,` + deadlineSQL + ` FROM bard_directory
        WHERE cluster_id=? AND lease_revision>? AND revision<=? AND payload IS NOT NULL`
		params = append(params, c.name, c.leaseCursor, since)
	}
	rows, err := tx.QueryContext(ctx, sqlText, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row rowChange
		if err = rows.Scan(&row.key, &row.rev, &row.data, &row.until); err != nil {
			return nil, err
		}
		row.beat = row.rev <= since && !full
		delta = append(delta, row)
	}
	return delta, rows.Err()
}

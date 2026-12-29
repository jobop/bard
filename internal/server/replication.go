package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const deadlineSQL = "COALESCE(TIMESTAMPDIFF(MICROSECOND,'1970-01-01 00:00:00',expires_at),0)"

var stalePublication = errors.New("stale publication")

// Both quota admission and queued writes race other replicas. Compare the
// actual committed descriptor and pin a replay to its original Store deadline.
func resolveChange(local *rowChange, remote rowChange, now int64) (bool, error) {
	if !strings.HasPrefix(local.key, "archives/") {
		return supersedes(*local, remote)
	}
	if !remote.active(now) {
		return true, nil
	}
	var next, old archived
	if err := json.Unmarshal(local.data, &next); err != nil {
		return false, err
	}
	if err := json.Unmarshal(remote.data, &old); err != nil {
		return false, err
	}
	if publicationConflict(next.Meta, old.Meta) {
		return false, stalePublication
	}
	if next.Meta.Revision == old.Meta.Revision && next.Stamp <= old.Stamp {
		return false, nil
	}
	start, end := next.Meta.StartedAt, next.Meta.ExpiresAt
	keepDeadline(&next, old, time.UnixMicro(now).Unix())
	if next.Meta.StartedAt != start || next.Meta.ExpiresAt != end {
		data, err := json.Marshal(next)
		if err != nil {
			return false, err
		}
		local.data, local.until = data, time.Unix(next.Meta.ExpiresAt, 0).UnixMicro()
	}
	return true, nil
}

func (r rowChange) active(now int64) bool {
	return r.data != nil && (r.until == 0 || r.until > now)
}

// A stale replica may still be renewing an older snapshot of the same node.
// Order by the publisher's registration, not by replay time or lease length.
func supersedes(local, remote rowChange) (bool, error) {
	if remote.data == nil {
		return true, nil
	}
	// Duplicate observations must never extend retention.
	if isEventKey(local.key) {
		return local.until < remote.until, nil
	}
	if bytes.Equal(local.data, remote.data) {
		return local.until > remote.until, nil
	}
	var a, b struct {
		Stamp int64 `json:"stamp"`
	}
	if err := json.Unmarshal(local.data, &a); err != nil {
		return false, err
	}
	if err := json.Unmarshal(remote.data, &b); err != nil {
		return false, err
	}
	return a.Stamp > b.Stamp, nil
}

func (s *Registry) flushPending(ctx context.Context) error {
	c := s.shared
	if c.pending.Load() == 0 {
		return nil
	}
	batch, err := readLocal(c.local, "pending ORDER BY queued LIMIT 64", 4<<20)
	if err != nil || len(batch) == 0 {
		return err
	}
	winners, err := c.commitBatch(ctx, batch, false)
	if err != nil {
		return err
	}
	return s.ackBatch(batch, winners)
}

// One revision and one transaction per batch, including conflict resolution.
// The SQL connection never owns a lock on local registration or discovery.
func (c *cluster) commitBatch(ctx context.Context, batch []rowChange, admit bool) (map[string]rowChange, error) {
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var rev int64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM bard_registry WHERE id=1 AND policy_hash=? FOR UPDATE`, c.policy).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, mismatch
	}
	if err != nil {
		return nil, err
	}
	rev++
	winners := map[string]rowChange{}
	var beats, registrations []rowChange
	for _, r := range batch {
		if r.until <= time.Now().UnixMicro() {
			continue
		}
		if r.data == nil {
			beats = append(beats, r)
		} else {
			registrations = append(registrations, r)
		}
	}
	if len(beats) > 0 {
		if err = c.commitBeats(ctx, tx, beats, winners); err != nil {
			return nil, err
		}
	}
	if len(registrations) == 0 {
		return winners, tx.Commit()
	}
	batch = registrations
	keys := []any{}
	for _, row := range batch {
		keys = append(keys, row.key)
	}
	rows, err := tx.QueryContext(ctx, `SELECT entry_key,revision,payload,`+deadlineSQL+` FROM bard_entries
      WHERE entry_key IN (?`+strings.Repeat(",?", len(batch)-1)+")", keys...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var row rowChange
		if err = rows.Scan(&row.key, &row.rev, &row.data, &row.until); err != nil {
			return nil, err
		}
		winners[row.key] = row
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var params []any
	var values []string
	now := time.Now().UnixMicro()
	used := -1
	for _, row := range batch {
		if row.until <= now {
			continue
		}
		current := winners[row.key]
		replace, err := resolveChange(&row, current, now)
		if errors.Is(err, stalePublication) && !admit {
			// The outbox adopts the winning descriptor on acknowledgement.
			continue
		}
		if err != nil {
			return nil, err
		}
		if !replace {
			continue
		}
		if c.maxArchivedSessions > 0 && strings.HasPrefix(row.key, "archives/") && !current.active(now) {
			if used < 0 {
				err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM bard_entries WHERE entry_key LIKE 'archives/%'
					AND payload IS NOT NULL AND (expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))`).Scan(&used)
				if err != nil {
					return nil, err
				}
			}
			if used >= c.maxArchivedSessions {
				if admit {
					return nil, catalogFull
				}
				// The old slot expired during an outage. Retry this key later.
				delete(winners, row.key)
				continue
			}
			used++
		}
		row.rev = rev
		winners[row.key] = row
		values = append(values, "(?,?,?,?)")
		params = append(params, row.key, rev, row.data, time.UnixMicro(row.until).UTC())
	}
	if len(values) > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO bard_entries(entry_key,revision,payload,expires_at) VALUES `+strings.Join(values, ",")+`
            ON DUPLICATE KEY UPDATE revision=VALUES(revision),payload=VALUES(payload),expires_at=VALUES(expires_at),lease_revision=0`, params...); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE bard_registry SET revision=? WHERE id=1", rev); err != nil {
			return nil, err
		}
	}
	return winners, tx.Commit()
}

// An acknowledgement can arrive after a newer pull. The pull already
// reconciled all pending entries up to its cursor.
func (s *Registry) ackBatch(batch []rowChange, winners map[string]rowChange) error {
	c := s.shared
	c.snapshot.Lock()
	defer c.snapshot.Unlock()
	changed := make([]rowChange, 0, len(batch))
	for _, sent := range batch {
		r, ok := winners[sent.key]
		if !ok || (!r.beat && r.rev <= c.cursor) {
			continue
		}
		changed = append(changed, r)
	}
	if len(changed) == 0 {
		return nil
	}
	return s.mergeDirectory(false, changed)
}

// The cluster row serializes lease sequence assignment and directory writes.
// Only keys, base revisions and absolute deadlines travel on the heartbeat path.
func (c *cluster) commitBeats(ctx context.Context, tx *sql.Tx, beats []rowChange, winners map[string]rowChange) error {
	var seq int64
	if err := tx.QueryRowContext(ctx, "SELECT lease_revision FROM bard_registry WHERE id=1").Scan(&seq); err != nil {
		return err
	}
	var values []string
	var params []any
	for _, r := range beats {
		values = append(values, "SELECT CAST(? AS BINARY) k, CAST(? AS SIGNED) rev, CAST(? AS DATETIME(6)) deadline")
		params = append(params, r.key, r.rev, time.UnixMicro(r.until).UTC())
	}
	params = append(params, seq+1)
	result, err := tx.ExecContext(ctx, `UPDATE bard_entries d JOIN (`+strings.Join(values, " UNION ALL ")+`) b
      ON d.entry_key=b.k AND d.revision=b.rev
      SET d.expires_at=GREATEST(d.expires_at,b.deadline),d.lease_revision=?
      WHERE d.payload IS NOT NULL`, params...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE bard_registry SET lease_revision=? WHERE id=1", seq+1); err != nil {
			return err
		}
	}
	if n == int64(len(beats)) {
		for _, r := range beats {
			r.beat = true
			winners[r.key] = r
		}
		return nil
	}
	// Rare race with expiry or re-registration. Re-read only on conflict.
	for _, r := range beats {
		var current rowChange
		current.key = r.key
		err = tx.QueryRowContext(ctx, "SELECT revision,payload,"+deadlineSQL+" FROM bard_entries WHERE entry_key=?", r.key).Scan(&current.rev, &current.data, &current.until)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		winners[r.key] = current
	}
	return nil
}

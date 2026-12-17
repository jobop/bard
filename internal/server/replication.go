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
		Meta  struct {
			Revision int64 `json:"revision"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(local.data, &a); err != nil {
		return false, err
	}
	if err := json.Unmarshal(remote.data, &b); err != nil {
		return false, err
	}
	if a.Meta.Revision != b.Meta.Revision {
		return a.Meta.Revision > b.Meta.Revision, nil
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
	winners, err := c.commitBatch(ctx, batch)
	if err != nil {
		return err
	}
	return s.ackBatch(batch, winners)
}

// One revision and one transaction per batch, including conflict resolution.
// The SQL connection never owns a lock on local registration or discovery.
func (c *cluster) commitBatch(ctx context.Context, batch []rowChange) (map[string]rowChange, error) {
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var rev int64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM bard_clusters WHERE cluster_id=? AND policy_generation=? AND policy_hash=? FOR UPDATE`, c.name, c.generation, c.policy).Scan(&rev)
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
	keys := []any{c.name}
	for _, row := range batch {
		keys = append(keys, row.key)
	}
	rows, err := tx.QueryContext(ctx, `SELECT entry_key,revision,payload,`+deadlineSQL+` FROM bard_directory
      WHERE cluster_id=? AND entry_key IN (?`+strings.Repeat(",?", len(batch)-1)+")", keys...)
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
	for _, row := range batch {
		if row.until <= now {
			continue
		}
		replace, err := supersedes(row, winners[row.key])
		if err != nil {
			return nil, err
		}
		if !replace {
			continue
		}
		row.rev = rev
		winners[row.key] = row
		values = append(values, "(?,?,?,?,?)")
		params = append(params, c.name, row.key, rev, row.data, time.UnixMicro(row.until).UTC())
	}
	if len(values) > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO bard_directory(cluster_id,entry_key,revision,payload,expires_at) VALUES `+strings.Join(values, ",")+`
            ON DUPLICATE KEY UPDATE revision=VALUES(revision),payload=VALUES(payload),expires_at=VALUES(expires_at),lease_revision=0`, params...); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE bard_clusters SET revision=? WHERE cluster_id=?", rev, c.name); err != nil {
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
	if err := tx.QueryRowContext(ctx, "SELECT lease_revision FROM bard_clusters WHERE cluster_id=?", c.name).Scan(&seq); err != nil {
		return err
	}
	var values []string
	var params []any
	for _, r := range beats {
		values = append(values, "SELECT CAST(? AS BINARY) k, CAST(? AS SIGNED) rev, CAST(? AS DATETIME(6)) deadline")
		params = append(params, r.key, r.rev, time.UnixMicro(r.until).UTC())
	}
	params = append(params, seq+1, c.name)
	result, err := tx.ExecContext(ctx, `UPDATE bard_directory d JOIN (`+strings.Join(values, " UNION ALL ")+`) b
      ON d.entry_key=b.k AND d.revision=b.rev
      SET d.expires_at=GREATEST(d.expires_at,b.deadline),d.lease_revision=?
      WHERE d.cluster_id=? AND d.payload IS NOT NULL`, params...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE bard_clusters SET lease_revision=? WHERE cluster_id=?", seq+1, c.name); err != nil {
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
		err = tx.QueryRowContext(ctx, "SELECT revision,payload,"+deadlineSQL+" FROM bard_directory WHERE cluster_id=? AND entry_key=?", c.name, r.key).Scan(&current.rev, &current.data, &current.until)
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

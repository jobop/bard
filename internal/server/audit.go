package server

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Compare the clean replica only. The outbox is overlaid after each repair.
// Read the digest and any replacement payload in the same MySQL snapshot.
func (c *cluster) audit(ctx context.Context, tx *sql.Tx) ([]rowChange, error) {
	type fingerprint struct {
		rev, until int64
		hash       string
	}
	local := map[string]fingerprint{}
	rows, err := c.local.QueryContext(ctx, "SELECT k,rev,until_us,payload FROM directory")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var f fingerprint
		var b []byte
		if err = rows.Scan(&k, &f.rev, &f.until, &b); err != nil {
			return nil, err
		}
		f.hash = api.Digest(b)
		local[k] = f
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT entry_key,revision,`+deadlineSQL+`,SHA2(payload,256)
        FROM bard_directory WHERE cluster_id=? AND payload IS NOT NULL`, c.name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	var delta []rowChange
	now := time.Now().UnixMicro()
	for rows.Next() {
		var k string
		var f fingerprint
		if err = rows.Scan(&k, &f.rev, &f.until, &f.hash); err != nil {
			return nil, err
		}
		old, ok := local[k]
		delete(local, k)
		if old == f || !ok && f.until > 0 && f.until <= now {
			continue
		}
		if ok && old.rev == f.rev && old.hash == f.hash && old.until < f.until && strings.HasPrefix(k, "nodes/") {
			delta = append(delta, rowChange{key: k, rev: f.rev, until: f.until, beat: true})
		} else {
			keys = append(keys, k)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for k := range local {
		delta = append(delta, rowChange{key: k})
	}
	for len(keys) > 0 {
		n := min(64, len(keys))
		args := []any{c.name}
		for _, k := range keys[:n] {
			args = append(args, k)
		}
		keys = keys[n:]
		data, err := tx.QueryContext(ctx, `SELECT entry_key,revision,payload,`+deadlineSQL+`
            FROM bard_directory WHERE cluster_id=? AND entry_key IN (?`+strings.Repeat(",?", n-1)+")", args...)
		if err != nil {
			return nil, err
		}
		for data.Next() {
			var r rowChange
			if err = data.Scan(&r.key, &r.rev, &r.data, &r.until); err != nil {
				data.Close()
				return nil, err
			}
			delta = append(delta, r)
		}
		if err = data.Err(); err != nil {
			return nil, err
		}
	}
	return delta, nil
}

package archive

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
)

// A replica leases one immutable object at a time. Database locks are
// released before S3 I/O. Crashes leave a retryable lease in the shared DB.
func (s *indexedStore) collect(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := s.sweep(ctx); err != nil && ctx.Err() == nil {
			log.Printf("Store transfer deferred: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func (s *indexedStore) sweep(ctx context.Context) error {
	if s.locked != nil {
		return s.syncLocked(ctx)
	}
	b := s.objects.bucket
	if _, err := s.db.ExecContext(ctx, "DELETE FROM bard_store_heads WHERE bucket=? AND expires_at<=UNIX_TIMESTAMP() LIMIT 128", b); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, "DELETE FROM bard_store_receipts WHERE until_at<=UNIX_TIMESTAMP() LIMIT 128"); err != nil {
		return err
	}
	for range 64 {
		if err := s.transfer(ctx); errors.Is(err, sql.ErrNoRows) {
			break
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *indexedStore) transfer(ctx context.Context) error {
	b := s.objects.bucket
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, data, policy []byte
	var attempt int
	var retired bool
	err = tx.QueryRowContext(ctx, `SELECT object_id,pending_data,policy,attempts,cleanup_at<=UNIX_TIMESTAMP()
 FROM bard_store_objects WHERE bucket=? AND next_work<=UNIX_TIMESTAMP()
 ORDER BY next_work LIMIT 1 FOR UPDATE SKIP LOCKED`, b).Scan(&id, &data, &policy, &attempt, &retired)
	if err != nil {
		return err
	}
	if retired && attempt == 0 {
		if _, err = tx.ExecContext(ctx, "DELETE FROM bard_store_objects WHERE bucket=? AND object_id=?", b, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	attempt++
	_, err = tx.ExecContext(ctx, `UPDATE bard_store_objects SET attempts=?,lease_until=UNIX_TIMESTAMP()+120,next_work=UNIX_TIMESTAMP()+120
 WHERE bucket=? AND object_id=?`, attempt, b, id)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}

	ioctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	name := objectPath(id)
	if retired {
		err = s.objects.client.RemoveObject(ioctx, b, name, minio.RemoveObjectOptions{})
		if err == nil {
			_, err = s.db.ExecContext(ctx, "DELETE FROM bard_store_objects WHERE bucket=? AND object_id=? AND attempts=?", b, id, attempt)
			return err
		}
	} else {
		var p api.Publication
		err = json.Unmarshal(policy, &p)
		if err == nil {
			data, err = decodePending(data, p.Meta.Size)
		}
		if err != nil || api.Digest(data) != p.Meta.Version {
			err = errors.New("corrupt pending Store body")
		} else {
			_, err = s.objects.client.PutObject(ioctx, b, name, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true})
		}
		if err == nil {
			// A concurrent retirement sets cleanup_at=0, making deletion due immediately.
			_, err = s.db.ExecContext(ctx, `UPDATE bard_store_objects SET pending_data=NULL,next_work=cleanup_at,lease_until=0
       WHERE bucket=? AND object_id=? AND attempts=?`, b, id, attempt)
			return err
		}
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE bard_store_objects SET lease_until=0,next_work=UNIX_TIMESTAMP()+?
 WHERE bucket=? AND object_id=? AND attempts=?`, 1<<min(attempt, 6), b, id, attempt)
	return err
}

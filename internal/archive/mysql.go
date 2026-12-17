package archive

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/mysqlconn"
	"github.com/klauspost/compress/s2"
)

// OpenStore is the HTTP Store entry point. Direct S3 clients never use this index.
func OpenStore(c api.Config) (Store, error) {
	storage, index := c.Storage, c.MySQL
	if c.Namespace == "" {
		c.Namespace = api.DefaultNamespace
	}
	if c.Redis != nil {
		return openRedisStore(c)
	}
	if index == nil {
		return Open(storage)
	}
	if storage.Type != "s3" {
		return nil, errors.New("store.mysql requires storage.type: s3")
	}
	if index.Cluster != "" || index.Generation != 0 || index.MaxPending < 0 || index.AuditSeconds != 0 || index.TombstoneRevisions != 0 {
		return nil, errors.New("registry settings are not supported in store.mysql")
	}
	cfg, err := mysqlconn.Config(*index)
	if err != nil {
		return nil, fmt.Errorf("store.mysql: %w", err)
	}
	backend, err := Open(storage)
	if err != nil {
		return nil, err
	}
	// Short GC scans must not gap-lock new queue entries.
	cfg.Params = map[string]string{"transaction_isolation": "'READ-COMMITTED'"}
	cfg.InterpolateParams = true
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(24)
	db.SetMaxIdleConns(6)
	db.SetConnMaxLifetime(5 * time.Minute)
	q, err := openQueue(c)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("store.mysql queue: %w", err)
	}
	// Only a previously validated replica can restart during an outage.
	probe, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	rows, err := db.QueryContext(probe, "SELECT h.current_id,h.previous_id,h.session_key,h.expires_at,o.policy,o.cleanup_at,o.pending_data,o.next_work,o.lease_until,o.attempts,r.ticket,r.receipt,r.until_at FROM bard_store_heads h JOIN bard_store_objects o ON o.bucket=h.bucket AND o.object_id=h.current_id JOIN bard_store_receipts r ON 1=0 LIMIT 0")
	if err == nil {
		rows.Close()
		_, err = q.Exec("PRAGMA user_version=1")
	} else if indexError(context.Background(), err) == errIndexOffline {
		var valid int
		if q.QueryRow("PRAGMA user_version").Scan(&valid) == nil && valid == 1 {
			err = nil
		}
	}
	if err != nil {
		db.Close()
		q.Close()
		return nil, fmt.Errorf("store.mysql (check deploy/store-mysql.sql): %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &indexedStore{queue: q, replayed: make(chan struct{}), objects: backend.(objectStore), db: db, cancel: cancel, done: make(chan struct{})}
	go s.collect(ctx)
	go s.replay(ctx, Service{Store: s, Namespace: c.Namespace, Auth: c.Auth})
	return s, nil
}

type indexedStore struct {
	locked   *redisIndex
	queue    *writeQueue
	replayed chan struct{}
	cache    indexCache
	objects  objectStore
	db       *sql.DB
	cancel   context.CancelFunc
	done     chan struct{}
}

func (s *indexedStore) Close() error {
	s.cancel()
	<-s.done
	<-s.replayed
	if s.locked != nil {
		return errors.Join(s.queue.Close(), s.locked.client.Close())
	}
	return errors.Join(s.queue.Close(), s.db.Close())
}

func (s *indexedStore) Put(ctx context.Context, key string, data []byte, m api.Meta) error {
	var doc stored
	if json.Unmarshal(data, &doc) != nil || doc.Meta.Version != m.Version || api.Digest(doc.Data) != m.Version {
		return failure(422, "invalid snapshot")
	}
	doc.Meta.StoreBase = m.StoreBase
	return s.putVersion(ctx, key, doc)
}

func (s *indexedStore) Get(ctx context.Context, key string) ([]byte, error) {
	doc, _, err := s.getVersion(ctx, key, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

type indexHead struct {
	current, previous []byte
	policy            api.Publication
	expired, pending  bool
}

// The index is read from the writer. A missing unexpired object must not
// turn a replacement into a create.
func (s *indexedStore) head(ctx context.Context, key string) (indexHead, error) {
	var h indexHead
	var policy []byte
	query, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	err := s.db.QueryRowContext(query, `SELECT h.current_id,h.previous_id,h.expires_at<=UNIX_TIMESTAMP(),o.policy,o.pending_data IS NOT NULL
 FROM bard_store_heads h LEFT JOIN bard_store_objects o ON o.bucket=h.bucket AND o.object_id=h.current_id
 WHERE h.bucket=? AND h.session_key=?`, s.objects.bucket, key).Scan(&h.current, &h.previous, &h.expired, &policy, &h.pending)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, indexError(ctx, err)
	}
	if !h.expired && (json.Unmarshal(policy, &h.policy) != nil || !h.policy.Meta.Valid()) {
		return h, failure(502, "missing or invalid Session index policy")
	}
	return h, nil
}

func objectPath(id []byte) string { return "bard/index/v1/" + hex.EncodeToString(id) }

func (s *indexedStore) getVersion(ctx context.Context, key, version string) (stored, api.Meta, error) {
	if s.locked != nil {
		return s.getLocked(ctx, key, version)
	}
	checked := time.Now()
	h, err := s.head(ctx, key)
	head := h.policy.Meta
	if err != nil {
		return stored{}, head, err
	}
	if h.current == nil || h.expired {
		return stored{}, head, ErrMissing
	}
	id := h.current
	doc := stored{Publication: h.policy}
	if version != "" && version != head.Version {
		if h.previous == nil {
			return stored{}, head, ErrConflict
		}
		var policy []byte
		query, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		err = s.db.QueryRowContext(query, "SELECT policy,pending_data IS NOT NULL FROM bard_store_objects WHERE bucket=? AND object_id=? AND cleanup_at>UNIX_TIMESTAMP()", s.objects.bucket, h.previous).Scan(&policy, &h.pending)
		if errors.Is(err, sql.ErrNoRows) {
			return stored{}, head, ErrConflict
		}
		if err != nil {
			return stored{}, head, indexError(ctx, err)
		}
		doc = stored{}
		if json.Unmarshal(policy, &doc.Publication) != nil {
			return stored{}, head, failure(502, "invalid previous policy")
		}
		if doc.Meta.Version != version {
			return stored{}, head, ErrConflict
		}
		id = h.previous
	}
	if cached, ok := s.cache.lookup(key, doc.Meta.Version, false); ok {
		doc.Data = cached.Data
	} else {
		if h.pending {
			err = s.db.QueryRowContext(ctx, "SELECT pending_data FROM bard_store_objects WHERE bucket=? AND object_id=?", s.objects.bucket, id).Scan(&doc.Data)
			if errors.Is(err, sql.ErrNoRows) {
				return stored{}, head, ErrConflict
			}
			if err != nil {
				return stored{}, head, indexError(ctx, err)
			}
		}
		if doc.Data != nil {
			doc.Data, err = decodePending(doc.Data, doc.Meta.Size)
		} else {
			doc.Data, err = s.objects.Get(ctx, objectPath(id))
		}
		if err == nil && api.Digest(doc.Data) != doc.Meta.Version {
			return stored{}, head, failure(422, "corrupt snapshot")
		}
	}
	if err == nil {
		s.cache.remember(key, doc, head, checked)
	}
	if errors.Is(err, ErrMissing) {
		err = failure(502, "indexed object unavailable")
	}
	return doc, head, err
}

func (s *indexedStore) putVersion(ctx context.Context, key string, doc stored) error {
	if s.locked != nil {
		return s.putLocked(ctx, key, doc)
	}
	checked := time.Now()
	h, err := s.head(ctx, key)
	if err != nil {
		return err
	}
	if doc.Meta.StoreConflict(h.policy.Meta) {
		return ErrConflict
	}
	policy, err := json.Marshal(doc.Publication)
	if err != nil {
		return err
	}
	id := make([]byte, 32)
	if _, err = rand.Read(id); err != nil {
		return err
	}
	body := s2.Encode(nil, doc.Data)
	for attempt := 0; attempt < 5; attempt++ {
		err = s.publish(ctx, key, id, h, doc.Meta, policy, body)
		var dbErr *mysql.MySQLError
		if !errors.As(err, &dbErr) || dbErr.Number != 1213 {
			break
		}
	}
	err = indexError(ctx, err)
	if err != nil && !errors.Is(err, ErrConflict) {
		log.Printf("Store commit failed: %v", err)
	}
	if err == nil {
		s.cache.remember(key, doc, doc.Meta, checked)
	}
	return err
}

// The token changes on every successful write, including same-content
// changes. Compare it again in SQL to close the race after the initial read.
func (s *indexedStore) publish(ctx context.Context, key string, id []byte, h indexHead, m api.Meta, policy, body []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	bucket := s.objects.bucket
	// A committed head must always have durable data, even before the
	// first upload attempt. Rollback also discards the losing writer's body.
	result, err := tx.ExecContext(ctx, `INSERT INTO bard_store_objects
 (bucket,object_id,policy,cleanup_at,pending_data,next_work)
 SELECT ?,?,?,?,?,UNIX_TIMESTAMP()+1 WHERE ?>UNIX_TIMESTAMP()`, bucket, id, policy, m.ExpiresAt, body, m.ExpiresAt)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	if h.current == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO bard_store_heads(bucket,session_key,current_id,expires_at) VALUES(?,?,?,?)`, bucket, key, id, m.ExpiresAt)
		var sqlErr *mysql.MySQLError
		if errors.As(err, &sqlErr) && sqlErr.Number == 1062 {
			return ErrConflict
		}
		if err != nil {
			return err
		}
	} else {
		keep, retire := h.current, h.previous
		if h.expired || m.Version == h.policy.Meta.Version {
			keep, retire = h.previous, h.current
		}
		var expiredPrevious []byte
		if h.expired {
			keep, expiredPrevious = nil, h.previous
		}
		result, err = tx.ExecContext(ctx, `UPDATE bard_store_heads SET current_id=?,previous_id=?,expires_at=?
 WHERE bucket=? AND session_key=? AND current_id=? AND (expires_at<=UNIX_TIMESTAMP())=?`, id, keep, m.ExpiresAt, bucket, key, h.current, h.expired)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		if retire != nil {
			if result, err = tx.ExecContext(ctx, "DELETE FROM bard_store_objects WHERE bucket=? AND object_id IN (?,?) AND attempts=0", bucket, retire, expiredPrevious); err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 || expiredPrevious != nil {
				if _, err = tx.ExecContext(ctx, "UPDATE bard_store_objects SET cleanup_at=0,next_work=lease_until WHERE bucket=? AND object_id IN (?,?)", bucket, retire, expiredPrevious); err != nil {
					return err
				}
			}
		}
	}
	// Persist replay outcomes atomically with the head, even if the
	// accepting replica crashes before updating its local receipt.
	if ticket, ok := ctx.Value(replayKey{}).(string); ok {
		receipt, _ := json.Marshal(m.StoreReceipt())
		if _, err = tx.ExecContext(ctx, "INSERT INTO bard_store_receipts(ticket,receipt,until_at) VALUES(?,?,?)", ticket, receipt, m.ExpiresAt+86400); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Bound allocation before decoding persisted pending data. The digest
// and S3 object always refer to the original uncompressed bytes.
func decodePending(data []byte, size int) ([]byte, error) {
	n, err := s2.DecodedLen(data)
	if err != nil || n != size || size < 1 || size > api.MaxFile {
		return nil, failure(422, "invalid pending size")
	}
	return s2.Decode(nil, data)
}

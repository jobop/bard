package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("stale or conflicting session revision")

// The head policy and bounded body set commit in one WAL transaction.
// The registry has no handle to this database.
type fileStore struct{ *sql.DB }

func openFile(dir string) (Store, error) {
	if dir == "" {
		return nil, errors.New("file store requires a private path")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dir, "sessions.sqlite"))
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := localfs.SQLiteURL(path)
	u.RawQuery = "_txlock=immediate"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS snapshots(k TEXT PRIMARY KEY,body BLOB NOT NULL,expires INTEGER NOT NULL,revision INTEGER NOT NULL,version TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS expiry ON snapshots(expires);
 CREATE TABLE IF NOT EXISTS bodies(k TEXT,version TEXT,policy BLOB NOT NULL,data BLOB NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(k,version));
 CREATE INDEX IF NOT EXISTS body_expiry ON bodies(expires);
 CREATE TRIGGER IF NOT EXISTS drop_bodies AFTER DELETE ON snapshots BEGIN DELETE FROM bodies WHERE k=old.k; END;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &fileStore{db}, nil
}

// The Go Store interface still accepts and returns complete envelopes.
func (f *fileStore) Put(ctx context.Context, k string, b []byte, m api.Meta) error {
	var doc stored
	if json.Unmarshal(b, &doc) != nil || doc.Meta.Version != m.Version {
		return failure(422, "invalid snapshot")
	}
	doc.Meta.StoreBase = m.StoreBase
	return f.putVersion(ctx, k, doc)
}
func (f *fileStore) Get(ctx context.Context, k string) ([]byte, error) {
	doc, _, err := f.getVersion(ctx, k, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// BEGIN IMMEDIATE makes the revision check and eviction atomic even across
// separate Store processes sharing this local database. Only the small head
// policy is read on overwrite. Older inline records migrate on first change.
func (f *fileStore) putVersion(ctx context.Context, k string, doc stored) error {
	tx, err := f.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for _, q := range []string{
		"DELETE FROM snapshots WHERE rowid IN (SELECT rowid FROM snapshots WHERE expires<=? LIMIT 128)",
		"DELETE FROM bodies WHERE rowid IN (SELECT rowid FROM bodies WHERE expires<=? LIMIT 128)",
	} {
		if _, err = tx.ExecContext(ctx, q, now); err != nil {
			return err
		}
	}
	var old stored
	var head []byte
	err = tx.QueryRowContext(ctx, "SELECT body FROM snapshots WHERE k=? AND expires>?", k, now).Scan(&head)
	if err == nil {
		if json.Unmarshal(head, &old) != nil || old.Session != doc.Session || !old.Meta.Valid() {
			return failure(422, "invalid stored policy")
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	m := doc.Meta
	if m.StoreConflict(old.Meta) {
		return ErrConflict
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM bodies WHERE k=? AND version<>?", k, old.Meta.Version); err != nil {
		return err
	}
	insert := func(d stored) ([]byte, error) {
		policy, e := json.Marshal(d.Publication)
		if e != nil {
			return nil, e
		}
		_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO bodies(k,version,policy,data,expires) VALUES(?,?,?,?,?)", k, d.Meta.Version, policy, d.Data, d.Meta.ExpiresAt)
		return policy, e
	}
	if len(old.Data) > 0 && old.Meta.Version != m.Version {
		if _, err = insert(old); err != nil {
			return err
		}
	}
	policy, err := insert(doc)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO snapshots VALUES(?,?,?,?,?) ON CONFLICT(k) DO UPDATE SET
 body=excluded.body, expires=excluded.expires, revision=excluded.revision, version=excluded.version`, k, policy, m.ExpiresAt, m.Revision, m.Version); err != nil {
		return err
	}
	return tx.Commit()
}

// Join against the head in one read snapshot. Never decode an unrelated body.
func (f *fileStore) getVersion(ctx context.Context, k, version string) (stored, api.Meta, error) {
	var head, doc stored
	var header, policy, data []byte
	now := time.Now().Unix()
	err := f.QueryRowContext(ctx, `SELECT h.body,b.policy,b.data FROM snapshots h LEFT JOIN bodies b
 ON b.k=h.k AND b.version=coalesce(nullif(?,''),h.version)
 WHERE h.k=? AND h.expires>?`, version, k, now).Scan(&header, &policy, &data)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = f.ExecContext(ctx, "DELETE FROM snapshots WHERE k=? AND expires<=?", k, now)
		return doc, head.Meta, ErrMissing
	}
	if err != nil {
		return doc, head.Meta, err
	}
	if json.Unmarshal(header, &head) != nil {
		return doc, head.Meta, failure(422, "invalid head")
	}
	if policy == nil {
		if head.Previous != nil && head.Previous.Meta.Version == version {
			return *head.Previous, head.Meta, nil
		}
		return head, head.Meta, nil
	}
	if json.Unmarshal(policy, &doc.Publication) != nil || head.Session != doc.Session ||
		version == "" && doc.Meta.Version != head.Meta.Version {
		return doc, head.Meta, failure(422, "invalid body policy")
	}
	doc.Data = data
	return doc, head.Meta, nil
}

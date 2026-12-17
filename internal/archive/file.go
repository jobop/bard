package archive

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("stale or conflicting session revision")

// Keep the ACL, expiry and body in one durable, atomically replaced row.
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
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; CREATE TABLE IF NOT EXISTS snapshots(k TEXT PRIMARY KEY,body BLOB NOT NULL,expires INTEGER NOT NULL,revision INTEGER NOT NULL,version TEXT NOT NULL); CREATE INDEX IF NOT EXISTS expiry ON snapshots(expires)")
	if err != nil {
		db.Close()
		return nil, err
	}
	return &fileStore{db}, nil
}
func (f *fileStore) Put(ctx context.Context, k string, b []byte, m api.Meta) error {
	f.sweep(ctx, time.Now().Unix())
	const upsert = `INSERT INTO snapshots VALUES(?,?,?,?,?)
ON CONFLICT(k) DO UPDATE SET body=excluded.body, expires=excluded.expires,
    revision=excluded.revision, version=excluded.version
WHERE snapshots.revision < excluded.revision
   OR (snapshots.revision=excluded.revision AND (excluded.revision=0 OR (? AND snapshots.version=excluded.version)))
   OR snapshots.expires<=?`
	res, err := f.ExecContext(ctx, upsert, k, b, m.ExpiresAt, m.Revision, m.Version, m.Format != "session-json", time.Now().Unix())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}
func (f *fileStore) Get(ctx context.Context, k string) ([]byte, error) {
	var data []byte
	err := f.QueryRowContext(ctx, "SELECT body FROM snapshots WHERE k=? AND expires>?", k, time.Now().Unix()).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = f.ExecContext(ctx, "DELETE FROM snapshots WHERE k=? AND expires<=?", k, time.Now().Unix())
		return nil, ErrMissing
	}
	return data, err
}
func (f *fileStore) sweep(ctx context.Context, now int64) {
	_, _ = f.ExecContext(ctx, "DELETE FROM snapshots WHERE k IN (SELECT k FROM snapshots WHERE expires<=? LIMIT 128)", now)
}

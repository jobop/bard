package daemon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
	_ "modernc.org/sqlite"
)

// SQLite holds the authorized view and the hashes of the corresponding
// server records. WAL readers stay on the last commit while a stream arrives.
type directoryIndex struct {
	db       *sql.DB
	manifest *api.Manifest // Only the synchronization loop updates this.
}

type checkpoint struct {
	Scope, Remote string
	Fetched       time.Time
	Header        api.Graph
	Hashes        *api.Manifest
}

func (d *Daemon) openIndex(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || !localfs.Private(path, info) {
			return errors.New("invalid topology index file")
		}
	} else if os.IsNotExist(err) {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
	} else {
		return err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	u := localfs.SQLiteURL(absolute)
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(3000)&_pragma=cache_size(-4096)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return err
	}
	defer func() {
		if d.index == nil {
			db.Close()
		}
	}()
	db.SetMaxOpenConns(12)
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS state (id INTEGER PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS records (
   kind TEXT NOT NULL,id TEXT NOT NULL,bucket INTEGER NOT NULL,digest TEXT NOT NULL,
   data BLOB NOT NULL,expires INTEGER NOT NULL,callee TEXT NOT NULL,local INTEGER NOT NULL,
   PRIMARY KEY(kind,id)) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS shard ON records(bucket);
 CREATE INDEX IF NOT EXISTS activation ON records(kind,callee);
 CREATE INDEX IF NOT EXISTS local_calls ON records(kind,local);
 CREATE INDEX IF NOT EXISTS deadline ON records(expires);`)
	if err != nil {
		return err
	}
	var raw []byte
	err = db.QueryRow("SELECT data FROM state WHERE id=1").Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var c checkpoint
	idx := &directoryIndex{db: db}
	if len(raw) > 0 && json.Unmarshal(raw, &c) == nil && c.Scope == d.checkpointKey && c.Remote != "" && c.Hashes != nil && c.Header.Version != "" && c.Header.SessionTTLSeconds > 0 && c.Header.SessionTTLSeconds <= 31536000 && !c.Fetched.After(time.Now()) && time.Since(c.Fetched) < time.Duration(c.Header.SessionTTLSeconds)*time.Second {
		d.graph, d.fetched, d.remoteVersion, d.failed, d.indexed = c.Header, c.Fetched, c.Remote, true, true
		idx.manifest = c.Hashes
	}
	d.index = idx
	return nil
}

// Close releases the directory database once the daemon stops serving.
func (d *Daemon) Close() error {
	if d.objects != nil {
		if closer, ok := d.objects.Store.(interface{ Close() error }); ok {
			defer closer.Close()
		}
	}
	if d.storeClient != nil {
		d.storeClient.CloseIdleConnections()
	}
	if d.lib.sourceDB != nil {
		defer d.lib.sourceDB.db.Close()
	}
	if d.index != nil {
		return d.index.db.Close()
	}
	return nil
}

type changes struct {
	d      *Daemon
	tx     *sql.Tx
	put    *sql.Stmt
	bucket int
	old    map[api.RecordKey]string
}

func (c *changes) BeginBucket(i int) error {
	c.bucket = i
	c.old = map[api.RecordKey]string{}
	rows, err := c.tx.Query("SELECT kind,id,digest FROM records WHERE bucket=?", i)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k api.RecordKey
		var hash string
		if err = rows.Scan(&k.Kind, &k.ID, &hash); err != nil {
			return err
		}
		c.old[k] = hash
	}
	return rows.Err()
}

func (c *changes) Put(k api.RecordKey, data []byte) error {
	digest := api.Digest(data)
	old := c.old[k]
	delete(c.old, k)
	if old == digest {
		return nil
	}
	cfg := c.d.lib.cfg
	var expiry int64
	var callee string
	var local bool
	switch k.Kind {
	case "s":
		if !api.ValidID(k.ID) {
			return errors.New("invalid directory session")
		}
		var m api.Meta
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		expiry = m.ExpiresAt
		if len(cfg.TopologyPostprocessors) > 0 {
			g, err := c.d.post.Apply(cfg.Node, cfg.Namespace, api.Graph{Sessions: map[string]api.Meta{k.ID: m}})
			if err != nil {
				return err
			}
			item, kept := g.Sessions[k.ID]
			if !kept {
				_, err = c.tx.Exec("DELETE FROM records WHERE kind=? AND id=?", k.Kind, k.ID)
				return err
			}
			if data, err = json.Marshal(item); err != nil {
				return err
			}
		}
	case "c":
		var call api.Invocation
		if !api.ValidCall(k.ID) || json.Unmarshal(data, &call) != nil || !api.ValidID(call.Callee) {
			return errors.New("invalid directory call")
		}
		expiry, callee = call.ExpiresAt, call.Callee
		own := func(id string) bool { return strings.HasPrefix(id, cfg.Node+"/") }
		local = own(callee) || own(call.Caller)
		for _, ids := range [][]string{call.Prior, call.Sources} {
			for _, id := range ids {
				local = local || own(id)
			}
		}
	case "p":
		if !api.ValidCall(k.ID) || string(data) != "null" {
			return errors.New("invalid parent hint")
		}
	default:
		return fmt.Errorf("unknown directory row %q", k.Kind)
	}
	_, err := c.put.Exec(k.Kind, k.ID, c.bucket, digest, data, expiry, callee, local)
	return err
}

func (c *changes) EndBucket() error {
	for k := range c.old {
		if _, err := c.tx.Exec("DELETE FROM records WHERE kind=? AND id=?", k.Kind, k.ID); err != nil {
			return err
		}
	}
	return nil
}

func (d *Daemon) ingest(r io.Reader, prev *api.Manifest) error {
	tx, err := d.index.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if prev == nil {
		if _, err = tx.Exec("DELETE FROM records"); err != nil {
			return err
		}
	}
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO records VALUES(?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	g, hashes, err := api.ReadDirectory(r, prev, &changes{d: d, tx: tx, put: stmt})
	if err != nil {
		return err
	}
	remote := g.Version
	g.Version = d.post.Version(d.lib.cfg.Node, d.lib.cfg.Namespace, remote)
	calls, parents, err := confirmationKeys(tx)
	if err != nil {
		return err
	}
	now := time.Now()
	raw, err := json.Marshal(checkpoint{d.checkpointKey, remote, now, g, hashes})
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO state VALUES(1,?)", raw); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err = tx.Commit(); err != nil {
		return err
	}
	d.index.manifest = hashes
	d.graph, d.remoteVersion, d.fetched, d.failed, d.indexed = g, remote, now, false, true
	d.retention.Store(g.SessionTTLSeconds)
	d.callTTL.Store(g.CallTTLSeconds)
	d.pages = nil
	d.archiveDirty.Store(true)
	if d.Discovery != nil {
		d.Discovery.Confirm(calls, parents...)
	}

	return nil
}

// Discovery only tests membership of local dispatch keys. It never needs
// another node's entire call history or any of the session descriptors.
func confirmationKeys(tx *sql.Tx) (map[string]api.Invocation, []string, error) {
	rows, err := tx.Query("SELECT kind,id FROM records WHERE kind='p' OR (kind='c' AND local=1)")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	calls := map[string]api.Invocation{}
	var parents []string
	for rows.Next() {
		var kind, id string
		if err = rows.Scan(&kind, &id); err != nil {
			return nil, nil, err
		}
		if kind == "p" {
			parents = append(parents, id)
		} else {
			calls[id] = api.Invocation{}
		}
	}
	return calls, parents, rows.Err()
}

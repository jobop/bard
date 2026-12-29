package daemon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
	"github.com/jobop/bard/internal/localfs"
)

// This index is disposable. The discovery checkpoint owns the identities
// and deadlines. Never recover a reader grant or a session body from SQLite.
type sourceIndex struct {
	scope string
	db    *sql.DB
	saved map[string]sourceEntry
}
type signature struct {
	Device, Inode  uint64
	Size, Modified int64
}
type sourceEntry struct {
	Path, Version, Format string
	Size, Count           int
	Start, Expires        int64
	File, Sidecar         signature
}

func signatureOf(info os.FileInfo) signature {
	if info == nil {
		return signature{}
	}
	sig := signature{Size: info.Size(), Modified: info.ModTime().UnixNano()}
	sig.Device, sig.Inode = localfs.FileID(info)
	return sig
}

func (d *Daemon) RecoverSources(socket string) error {
	if err := d.Discovery.Recover(socket + ".state"); err != nil {
		return err
	}
	if !d.lib.cfg.Publishes() {
		return nil
	}
	if err := d.openSources(socket); err != nil {
		log.Printf("source index unavailable, rebuilding in memory: %v", err)
	}
	return nil
}

func (d *Daemon) openSources(socket string) error {
	path, err := filepath.Abs(socket + ".sources.db")
	if err != nil {
		return err
	}
	f, err := localfs.OpenState(path)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	f.Close()
	if err != nil || !st.Mode().IsRegular() || !localfs.Private(path, st) {
		return errors.New("unsafe local source index")
	}
	u := localfs.SQLiteURL(path)
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(3000)")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if d.lib.sourceDB == nil {
			db.Close()
		}
	}()
	if _, err = db.Exec(`PRAGMA journal_mode=WAL;
	CREATE TABLE IF NOT EXISTS sources(id TEXT PRIMARY KEY,scope TEXT NOT NULL,entry BLOB NOT NULL);
	CREATE TABLE IF NOT EXISTS pending(id TEXT PRIMARY KEY,scope TEXT NOT NULL,expires INTEGER NOT NULL,meta BLOB NOT NULL)`); err != nil {
		return err
	}
	c := d.lib.cfg
	raw, err := json.Marshal([]any{"sources-v1", c.Node, c.Namespace, api.RegistryScope(), c.Sessions, c.AutoPublish, addresses(c), c.StoreAddress, c.StoreAuth().None(), c.SDKReaders})
	if err != nil {
		return err
	}
	scope := api.Digest(raw)
	if _, err = db.Exec("DELETE FROM sources WHERE scope<>?", scope); err != nil {
		return err
	}
	if _, err = db.Exec("DELETE FROM pending WHERE scope<>? OR expires<=?", scope, time.Now().Unix()); err != nil {
		return err
	}
	rows, err := db.Query("SELECT id,entry FROM sources")
	if err != nil {
		return err
	}
	defer rows.Close()
	idx := &sourceIndex{db: db, saved: map[string]sourceEntry{}, scope: scope}
	bindings := map[string]discovery.Binding{}
	for _, b := range d.Discovery.Bindings() {
		bindings[b.Session] = b
	}
	ttl := d.Discovery.Policy()
	if ttl == 0 {
		ttl = api.DefaultRetention
	}
	now := time.Now().Unix()
	starts := d.Discovery.Starts(now, ttl)
	restored := map[string]*snapshot{}
	for rows.Next() {
		var id string
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		var v sourceEntry
		if err = json.Unmarshal(raw, &v); err != nil {
			return err
		}
		idx.saved[id] = v
		alias, own := strings.CutPrefix(id, c.Node+"/")
		if !own || v.Start <= 0 || v.Start != starts[id] || v.Expires <= now || v.Start+ttl <= now {
			continue
		}
		var item snapshot
		var sidecar string
		if spec, ok := c.Sessions[alias]; ok {
			if spec.Path != v.Path || spec.Normalize() != nil {
				continue
			}
			item.meta = api.Meta{Harness: spec.Harness, Provider: spec.Provider, HarnessVersion: spec.HarnessVersion, Readers: spec.Readers, Metadata: spec.Metadata, Description: spec.Description}
		} else if b, ok := bindings[id]; ok {
			src := c.AutoPublish[b.Harness]
			adapter, ok := src.Adapter(b.Harness)
			if !ok {
				continue
			}
			rel, e := filepath.Rel(src.Path, v.Path)
			if e != nil || !filepath.IsLocal(rel) {
				continue
			}
			sidecar = adapter.Store.Sidecar(v.Path)
			item.auto = &automatic{binding: b, path: v.Path, source: src}
			if sidecar != "" {
				item.auto.sidecar, _ = os.Stat(sidecar)
			}
			if signatureOf(item.auto.sidecar) != v.Sidecar {
				continue
			}
			item.meta = api.Meta{Harness: b.Harness, Provider: b.Harness, Readers: src.Readers, Metadata: src.Metadata, Description: src.Description}
		} else {
			continue
		}
		info, e := os.Lstat(v.Path)
		if e != nil || !info.Mode().IsRegular() || signatureOf(info) != v.File {
			continue
		}
		item.meta.Version, item.meta.Size, item.meta.Count, item.meta.Format = v.Version, v.Size, v.Count, v.Format
		if !item.meta.Valid() {
			continue
		}
		item.info = info
		restored[id] = &item
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = db.Query("SELECT id,meta FROM pending")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		var m api.Meta
		if json.Unmarshal(raw, &m) == nil && m.Valid() && strings.HasPrefix(id, c.Node+"/") {
			d.pending.Store(id, m)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	d.lib.items = restored
	d.lib.setLeases(starts, ttl)
	d.lib.sourceDB = idx
	return nil
}

// Only the refresh loop writes this cache. Copy references under the lock
// and release it before SQLite I/O so a busy disk cannot block fetches.
func (l *library) persistSources() error {
	idx := l.sourceDB
	if idx == nil {
		return nil
	}
	l.RLock()
	next := make(map[string]sourceEntry, len(l.items))
	dirty := len(idx.saved) != len(l.items)
	for id, s := range l.items {
		m := l.stamp(id, s.meta)
		entry := sourceEntry{File: signatureOf(s.info), Version: m.Version, Format: m.Format, Size: m.Size, Count: m.Count, Start: m.StartedAt, Expires: m.ExpiresAt}
		if s.auto != nil {
			entry.Path = s.auto.path
			entry.Sidecar = signatureOf(s.auto.sidecar)
		} else {
			_, alias, _ := strings.Cut(id, "/")
			entry.Path = l.cfg.Sessions[alias].Path
		}
		next[id] = entry
		if entry != idx.saved[id] {
			dirty = true
		}
	}
	l.RUnlock()
	if !dirty {
		return nil
	}
	tx, err := idx.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id := range idx.saved {
		if _, kept := next[id]; !kept {
			if _, err = tx.Exec("DELETE FROM sources WHERE id=?", id); err != nil {
				return err
			}
		}
	}
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO sources(id,scope,entry) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for id, row := range next {
		if idx.saved[id] == row {
			continue
		}
		raw, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if _, err = stmt.Exec(id, idx.scope, raw); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		idx.saved = next
	}
	return err
}

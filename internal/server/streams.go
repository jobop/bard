package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

// The catalog holds publication references. A separate row per stream avoids
// rewriting every session for each dispatch, receipt or delta.
func (s *Registry) loadStreams() error {
	if s.streams != nil {
		return nil
	}
	path, err := filepath.Abs(s.cfg.Catalog + ".streams.sqlite")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	u := localfs.SQLiteURL(path)
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer func() {
		if s.streams == nil {
			db.Close()
		}
	}()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS streams (id TEXT PRIMARY KEY, open INTEGER NOT NULL, until_us INTEGER NOT NULL, payload BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS expiry ON streams(until_us)`)
	if err != nil {
		return err
	}
	now := time.Now()
	if _, err = db.Exec("DELETE FROM streams WHERE until_us<=?", now.UnixMicro()); err != nil {
		return err
	}
	rows, err := db.Query("SELECT id,open,until_us,payload FROM streams")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var open bool
		var until int64
		var payload []byte
		if err = rows.Scan(&id, &open, &until, &payload); err != nil {
			return err
		}
		parts := strings.Split(id, "/")
		if open != s.cfg.Auth.None() || len(parts) < 2 || len(parts) > 3 || len(parts) == 3 && !api.Version.MatchString(parts[2]) && !isEventKey(id) {
			return errors.New("invalid stream identity or catalog trust mode")
		}
		if !s.accepts(parts[1], parts[0]) {
			continue
		}
		var reg api.Registration
		if len(payload) > api.MaxRegistration || json.Unmarshal(payload, &reg) != nil || len(reg.Observations) > api.MaxObservations || len(reg.Sessions) > api.MaxNodeSessions {
			return errors.New("invalid persisted stream")
		}
		for _, event := range reg.Observations {
			if !event.Valid(parts[1]) {
				return errors.New("invalid persisted observation")
			}
		}
		for key, m := range reg.Sessions {
			if !api.ValidID(key) || !strings.HasPrefix(key, parts[1]+"/") || !m.Valid() {
				return errors.New("invalid persisted session")
			}
			if m.Retrieval != "" && !s.acceptsArchive(parts[0], m) {
				delete(reg.Sessions, key)
			}
		}
		deadline := time.UnixMicro(until)
		if ttl := streamExpiry(reg, now, s.cfg.CallTTLSeconds, s.cfg.SessionTTLSeconds); ttl.Before(deadline) {
			deadline = ttl
		}
		if deadline.After(now) {
			s.nodes[id] = lease{Registration: reg, until: deadline}
			s.trackLease(deadline)
			s.bump(parts[0])
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	s.streams = db
	return nil
}

// The caller serializes writes and installs the row in memory only after commit.
func (s *Registry) saveStream(id string, l lease) error {
	data, err := json.Marshal(l.Registration)
	if err != nil || len(data) > api.MaxRegistration {
		return errors.New("invalid stream payload")
	}
	_, err = s.streams.Exec(`INSERT OR REPLACE INTO streams(id,open,until_us,payload) VALUES(?,?,?,?)`, id, s.cfg.Auth.None(), l.until.UnixMicro(), data)
	return err
}

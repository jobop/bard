package server

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	_ "modernc.org/sqlite"
)

// A private file holds a clean directory and an independent durable outbox.
// A renewal references a specific revision instead of copying its payload.
func (s *Registry) openReplica() (bool, error) {
	c, cfg := s.shared, s.cfg.MySQL
	c.maxPending = cfg.MaxPending
	if c.maxPending == 0 {
		// A complete catch-up report must fit in an empty outbox.
		c.maxPending = api.MaxObservations + 1
	}
	dir := cfg.StateDir
	if dir == "" {
		dir = ".bard-registry"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	scope, _ := json.Marshal([]any{cfg.Address, cfg.Socket, cfg.Database, c.policy, s.cfg.Listen})
	path, err := filepath.Abs(filepath.Join(dir, api.Digest(scope)+".sqlite"))
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false, err
	}
	if err = f.Close(); err != nil {
		return false, err
	}
	c.local, err = sql.Open("sqlite", path)
	if err != nil {
		return false, err
	}
	c.local.SetMaxOpenConns(1)
	_, err = c.local.Exec(`PRAGMA locking_mode=EXCLUSIVE;
        PRAGMA journal_mode=WAL;
        PRAGMA synchronous=FULL;
        CREATE TABLE IF NOT EXISTS directory (
            k TEXT PRIMARY KEY,rev INTEGER NOT NULL,payload BLOB NOT NULL,
            until_us INTEGER NOT NULL);
        CREATE INDEX IF NOT EXISTS expiry ON directory(until_us);
        CREATE TABLE IF NOT EXISTS pending(
            k TEXT PRIMARY KEY, rev INTEGER NOT NULL, payload BLOB,
            until_us INTEGER NOT NULL, queued INTEGER NOT NULL);
        CREATE INDEX IF NOT EXISTS queue ON pending(queued);
        CREATE VIEW IF NOT EXISTS visible AS
        SELECT d.k,d.rev,d.payload,
            CASE WHEN p.rev=d.rev THEN MAX(d.until_us,p.until_us) ELSE d.until_us END AS until_us
        FROM directory d LEFT JOIN pending p USING(k)
        WHERE p.payload IS NULL
        UNION ALL SELECT k,rev,payload,until_us FROM pending WHERE payload IS NOT NULL;`)
	if err != nil {
		return false, err
	}
	var approved int
	if err = c.local.QueryRow("PRAGMA user_version").Scan(&approved); err != nil {
		return false, err
	}
	if approved != 1 {
		return false, nil
	}
	if err = s.expireLocal(); err != nil {
		return false, err
	}
	rows, err := readLocal(c.local, "visible", 0)
	if err != nil {
		return false, err
	}
	return true, s.install(rows, true)
}

type reader interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readLocal(db reader, clause string, maxBytes int, args ...any) ([]rowChange, error) {
	rows, err := db.Query("SELECT k,rev,payload,until_us FROM "+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []rowChange
	for rows.Next() {
		var r rowChange
		if err = rows.Scan(&r.key, &r.rev, &r.data, &r.until); err != nil {
			return nil, err
		}
		result = append(result, r)
		if maxBytes > 0 {
			maxBytes -= len(r.data)
			if maxBytes <= 0 {
				break
			}
		}
	}
	return result, rows.Err()
}

// Writers take s.write before s.mu. Neither lock is held during MySQL I/O.
func (s *Registry) install(rows []rowChange, full bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.shared
	if full {
		s.nextSweep = time.Time{}
		s.nodes = map[string]lease{}
		s.saved = map[string]archived{}
		s.ages = map[string]ageWindow{}
		s.routes = nil
		s.responses.clearViews()
		c.mods = map[string]map[string]int64{}
		c.versions = map[string]string{}
	}
	now := time.Now().UnixMicro()
	for _, row := range rows {
		deleted := row.data == nil || row.until > 0 && row.until <= now
		id, node := strings.CutPrefix(row.key, "nodes/")
		if node && row.beat {
			if l, ok := s.nodes[id]; ok && l.revision == row.rev && row.until > l.until.UnixMicro() {
				l.until = time.UnixMicro(row.until)
				s.nodes[id] = l
				s.trackLease(l.until)
			}
			continue
		}
		sourceRev := row.rev
		if !deleted {
			// A repair can change archived data without advancing its SQL revision.
			// Hash every payload, but keep lease-only updates version-neutral.
			digest := sha256.Sum256(row.data)
			row.rev = int64(binary.BigEndian.Uint64(digest[:8]))
		}
		if err := s.apply(row.key, row.data, row.rev, deleted); err != nil {
			return err
		}
		if l, ok := s.nodes[id]; node && ok && !deleted {
			if row.report != nil {
				l.report = row.report
			}
			l.revision = sourceRev
			l.until = time.UnixMicro(row.until)
			s.trackLease(l.until)
			s.nodes[id] = l
		}
	}
	return nil
}

func (s *Registry) expireLocal() error {
	s.write.Lock()
	defer s.write.Unlock()
	db := s.shared.local
	now := time.Now().UnixMicro()
	if _, err := db.Exec("DELETE FROM pending WHERE until_us<=?", now); err != nil {
		return err
	}
	// A pending heartbeat still depends on the base payload.
	if _, err := db.Exec(`DELETE FROM directory WHERE until_us>0 AND until_us<=?
      AND NOT EXISTS(SELECT 1 FROM pending p WHERE p.k=directory.k)`, now); err != nil {
		return err
	}
	return s.countPending(db)
}

type counter interface{ QueryRow(string, ...any) *sql.Row }

func (s *Registry) countPending(db counter) error {
	var count int64
	if err := db.QueryRow("SELECT COUNT(*) FROM pending").Scan(&count); err != nil {
		return err
	}
	s.shared.pending.Store(count)
	return nil
}

// A committed registration can supersede a queued write. Never remove a
// later registration or let a delayed receipt erase a newer heartbeat.
func mergeRow(tx *sql.Tx, row rowChange) error {
	if row.beat {
		r, err := tx.Exec("UPDATE directory SET until_us=MAX(until_us,?) WHERE k=? AND rev=?", row.until, row.key, row.rev)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return errMissingBase
		}
		_, err = tx.Exec("DELETE FROM pending WHERE k=? AND rev=? AND payload IS NULL AND until_us<=?", row.key, row.rev, row.until)
		return err
	}
	if row.data == nil {
		if _, err := tx.Exec("DELETE FROM directory WHERE k=?", row.key); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM pending WHERE k=? AND payload IS NULL", row.key)
		return err
	}
	if _, err := tx.Exec(`INSERT INTO directory(k,rev,payload,until_us) VALUES(?,?,?,?)
        ON CONFLICT(k) DO UPDATE SET rev=excluded.rev,payload=excluded.payload,until_us=excluded.until_us`,
		row.key, row.rev, row.data, row.until); err != nil {
		return err
	}
	p := rowChange{key: row.key}
	err := tx.QueryRow("SELECT rev,payload,until_us FROM pending WHERE k=?", row.key).Scan(&p.rev, &p.data, &p.until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.data != nil {
		ahead, err := resolveChange(&p, row, time.Now().UnixMicro())
		if err != nil && !errors.Is(err, stalePublication) {
			return err
		}
		if ahead && (isEventKey(row.key) || !bytes.Equal(p.data, row.data)) {
			return nil
		}
		if ahead {
			_, err = tx.Exec("UPDATE pending SET rev=?,payload=NULL WHERE k=?", row.rev, row.key)
			return err
		}
	} else if p.rev == row.rev && p.until > row.until {
		return nil
	}
	_, err = tx.Exec("DELETE FROM pending WHERE k=?", row.key)
	return err
}

var errMissingBase = errors.New("missing lease base")

func (s *Registry) mergeDirectory(full bool, delta []rowChange) error {
	for _, r := range delta {
		if r.data == nil {
			continue
		}
		if strings.HasPrefix(r.key, "nodes/") {
			var reg api.Registration
			if err := json.Unmarshal(r.data, &reg); err != nil {
				return err
			}
		} else {
			var a archived
			if err := json.Unmarshal(r.data, &a); err != nil {
				return err
			}
			if !a.Open {
				return errors.New("archive auth mode mismatch")
			}
		}
	}
	s.write.Lock()
	defer s.write.Unlock()
	c := s.shared
	tx, err := c.local.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if full {
		if _, err = tx.Exec("DELETE FROM directory"); err != nil {
			return err
		}
	}
	var applied []rowChange
	for _, r := range delta {
		if err = mergeRow(tx, r); err != nil {
			return err
		}
		if full {
			continue
		}
		if r.beat {
			var until int64
			err = tx.QueryRow("SELECT until_us FROM pending WHERE k=?", r.key).Scan(&until)
			if err == nil {
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			s.mu.Lock()
			_, ok := s.nodes[strings.TrimPrefix(r.key, "nodes/")]
			s.mu.Unlock()
			if ok {
				applied = append(applied, r)
				continue
			}
		}
		v := rowChange{key: r.key}
		err = tx.QueryRow("SELECT rev,payload,until_us FROM visible WHERE k=?", r.key).Scan(&v.rev, &v.data, &v.until)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		applied = append(applied, v)
	}
	if full {
		if _, err = tx.Exec(`DELETE FROM pending WHERE payload IS NULL AND NOT EXISTS
            (SELECT 1 FROM directory d WHERE d.k=pending.k AND d.rev=pending.rev)`); err != nil {
			return err
		}
		applied, err = readLocal(tx, "visible", 0)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = s.countPending(c.local); err != nil {
		return err
	}
	return s.install(applied, full)
}

// Do not revive a known superseded policy on a later offline restart.
func (c *cluster) fence() {
	c.fenced.Store(true)
	c.available.Store(false)
	if c.cancel != nil {
		c.cancel()
	}
	if _, err := c.local.Exec("PRAGMA user_version=0"); err != nil {
		log.Printf("persist policy fence: %v", err)
	}
}

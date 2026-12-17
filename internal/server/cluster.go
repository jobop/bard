package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jobop/bard/internal/api"
)

type cluster struct {
	gc                             chan struct{}
	appliedDirectory, appliedLease atomic.Int64
	writes                         chan *localWrite
	stopped                        chan struct{}
	leaseCursor                    int64
	readOnly, writeFailed, fenced  atomic.Bool
	lastAudit, repairs             atomic.Int64
	nextAudit                      time.Time
	flush                          chan struct{}
	// Only orders snapshot application and acknowledgements. Local requests
	// and outgoing MySQL transactions never acquire this mutex.
	snapshot            sync.Mutex
	local               *sql.DB
	maxPending          int
	pending             atomic.Int64
	available           atomic.Bool
	lastSuccess         atomic.Int64
	workers             sync.WaitGroup
	maxArchivedSessions int
	tombstoneRevisions  int64
	db                  *sql.DB
	name, policy        string
	generation          uint64
	cancel              context.CancelFunc
	healthy             atomic.Int64
	cursor              int64
	mods                map[string]map[string]int64
	versions            map[string]string
}

func clientConfig(c api.MySQL) (*mysql.Config, error) {
	if !api.Name.MatchString(c.Cluster) || c.Database == "" || c.User == "" {
		return nil, errors.New("mysql requires cluster, database and user")
	}
	if c.AuditSeconds < 0 || c.AuditSeconds > 86400 {
		return nil, errors.New("invalid mysql auditSeconds")
	}
	if c.MaxPending < 0 {
		return nil, errors.New("negative mysql maxPending")
	}
	if c.TombstoneRevisions < 0 {
		return nil, errors.New("mysql tombstoneRevisions must be nonnegative")
	}
	cfg := mysql.NewConfig()
	cfg.User = c.User
	cfg.DBName = c.Database
	cfg.Timeout = 2 * time.Second
	cfg.ReadTimeout = 4 * time.Second
	cfg.WriteTimeout = 4 * time.Second
	cfg.ClientFoundRows = true
	if c.PasswordEnv != "" {
		cfg.Passwd = os.Getenv(c.PasswordEnv)
		if cfg.Passwd == "" {
			return nil, errors.New("missing database password environment variable")
		}
	}
	if c.Socket != "" {
		if !filepath.IsAbs(c.Socket) || c.Address != "" {
			return nil, errors.New("provide one absolute socket or TCP address")
		}
		cfg.Net = "unix"
		cfg.Addr = c.Socket
	} else {
		host, port, e := net.SplitHostPort(c.Address)
		p, err := strconv.Atoi(port)
		if e != nil || host == "" || err != nil || p < 1 || p > 65535 {
			return nil, errors.New("invalid MySQL address")
		}
		cfg.Net = "tcp"
		cfg.Addr = c.Address
		if c.TLS != nil && !*c.TLS {
			log.Print("WARNING: mysql.tls=false disables MySQL transport encryption")
			return cfg, nil
		}
		cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if c.CA != "" {
			pem, e := os.ReadFile(c.CA)
			if e != nil {
				return nil, e
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(pem) {
				return nil, errors.New("invalid mysql CA")
			}
			cfg.TLS.RootCAs = roots
		}
	}
	return cfg, nil
}

func (s *Registry) startCluster() error {
	if s.cfg.Catalog != "" {
		return errors.New("mysql mode cannot use a local catalog")
	}
	conf := s.cfg.MySQL
	cfg, err := clientConfig(*conf)
	if err != nil {
		return err
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(24)
	db.SetMaxIdleConns(6)
	db.SetConnMaxLifetime(5 * time.Minute)
	// Replicas must agree on expiry semantics as well as access rules.
	policy := []any{s.cfg.Nodes, s.cfg.Archives, s.uploadLimit}
	if s.cfg.Auth.None() {
		policy = append(policy, "none")
	}
	policy = append(policy, "writeBehindV2", "sessionTTLSeconds", s.cfg.SessionTTLSeconds, "callTTLSeconds", s.cfg.CallTTLSeconds)
	if len(s.cfg.TopologyFilters) > 0 {
		policy = append(policy, s.cfg.TopologyFilters)
	}
	if s.cfg.MaxArchiveEvidence > 0 {
		policy = append(policy, "maxArchiveEvidence", s.cfg.MaxArchiveEvidence)
	}
	if s.cfg.MaxArchivedSessions > 0 {
		policy = append(policy, "maxArchivedSessions", s.cfg.MaxArchivedSessions)
	}
	if conf.TombstoneRevisions > 0 {
		policy = append(policy, "tombstoneRevisions", conf.TombstoneRevisions)
	}
	data, _ := json.Marshal(policy)
	ctx, cancel := context.WithCancel(context.Background())
	c := &cluster{maxArchivedSessions: s.cfg.MaxArchivedSessions, tombstoneRevisions: conf.TombstoneRevisions, db: db, name: conf.Cluster, generation: conf.Generation, policy: api.Digest(data), cancel: cancel}
	s.shared = c
	warm, err := s.openReplica()
	if err != nil {
		s.Close()
		return err
	}
	initial, done := context.WithTimeout(ctx, 4*time.Second)
	defer done()
	if err = c.claim(initial); err != nil {
		if errors.Is(err, mismatch) {
			c.fence()
		}
		if !warm || errors.Is(err, mismatch) || errors.Is(err, oldSchema) {
			s.Close()
			return err
		}
		log.Printf("starting from last approved directory: %v", err)
	}
	c.available.Store(warm)
	c.flush = make(chan struct{}, 1)
	c.writes = make(chan *localWrite, 128)
	c.stopped = make(chan struct{})
	c.gc = make(chan struct{}, 1)
	c.workers.Add(4)
	go s.writeLoop(ctx)
	go s.pullLoop(ctx)
	go s.pushLoop(ctx)
	go s.reclaimLoop(ctx)
	return nil
}
func (s *Registry) Close() {
	if s.streams != nil {
		s.streams.Close()
	}
	if c := s.shared; c != nil {
		c.cancel()
		c.workers.Wait()
		c.db.Close()
		if c.local != nil {
			c.local.Close()
		}
	}
}
func (c *cluster) ready() bool { return !c.fenced.Load() && c.available.Load() }
func (c *cluster) synced() bool {
	return c.ready() && !c.readOnly.Load() && !c.writeFailed.Load() && time.Since(time.Unix(0, c.healthy.Load())) < 8*time.Second
}

var oldSchema = errors.New("missing lease revisions: run deploy/mysql-lease-upgrade.sql before upgrading")
var mismatch = errors.New("cluster policy mismatch; check config and generation")

func (c *cluster) claim(ctx context.Context) error {
	// Fail before advancing policy_generation on an incompatible database.
	rows, err := c.db.QueryContext(ctx, "SELECT c.lease_revision,d.lease_revision FROM bard_clusters c,bard_directory d LIMIT 0")
	if err != nil {
		var m *mysql.MySQLError
		if errors.As(err, &m) && m.Number == 1054 {
			return oldSchema
		}
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.ExecContext(ctx, `INSERT INTO bard_clusters(cluster_id,policy_generation,policy_hash) VALUES(?,?,?)
 ON DUPLICATE KEY UPDATE cluster_id=cluster_id`, c.name, c.generation, c.policy)
	if e != nil {
		return e
	}
	var generation uint64
	var hash string
	if e = tx.QueryRowContext(ctx, "SELECT policy_generation,policy_hash FROM bard_clusters WHERE cluster_id=? FOR UPDATE", c.name).Scan(&generation, &hash); e != nil {
		return e
	}
	if c.generation < generation || c.generation == generation && hash != c.policy {
		return mismatch
	}
	if c.generation > generation {
		if _, e = tx.ExecContext(ctx, "UPDATE bard_clusters SET policy_generation=?,policy_hash=? WHERE cluster_id=?", c.generation, c.policy, c.name); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Serialize only directory changes. A revision cannot become visible before
// earlier writes commit, even when several replicas update the same namespace.
func (c *cluster) change(ctx context.Context, key string, payload []byte) error {
	tx, e := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var rev int64
	e = tx.QueryRowContext(ctx, `SELECT revision FROM bard_clusters WHERE cluster_id=? AND policy_generation=? AND policy_hash=? FOR UPDATE`, c.name, c.generation, c.policy).Scan(&rev)
	if errors.Is(e, sql.ErrNoRows) {
		return mismatch
	}
	if e != nil {
		return e
	}
	rev++
	if key == "" {
		// Keep tombstones so a disconnected replica can catch up after expiry.
		r, err := tx.ExecContext(ctx, `UPDATE bard_directory SET revision=?,payload=NULL,expires_at=NULL
 WHERE cluster_id=? AND expires_at<=UTC_TIMESTAMP(6) LIMIT 512`, rev, c.name)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil || n == 0 {
			return err
		}
		// Bound each sweep under the same revision lock as lease expiry.
		// Only expired rows have null payloads.
		if k := c.tombstoneRevisions; k > 0 && rev > k {
			if _, err := tx.ExecContext(ctx, `DELETE FROM bard_directory
    WHERE cluster_id=? AND (entry_key LIKE 'nodes/%' OR entry_key LIKE 'archives/%') AND payload IS NULL AND revision<=?
    ORDER BY revision LIMIT 512`, c.name, rev-k); err != nil {
				return err
			}
		}
	} else {
		var row archived
		if err := json.Unmarshal(payload, &row); err != nil {
			return err
		}
		var expires any
		if row.Meta.ExpiresAt > 0 {
			expires = time.Unix(row.Meta.ExpiresAt, 0).UTC()
		}
		// The revision lock serializes quota admission across all replicas.
		if c.maxArchivedSessions > 0 {
			var admit bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bard_directory WHERE cluster_id=? AND entry_key=? AND payload IS NOT NULL)
     OR (SELECT COUNT(*) FROM bard_directory WHERE cluster_id=? AND entry_key LIKE 'archives/%' AND payload IS NOT NULL AND (expires_at IS NULL OR expires_at>UTC_TIMESTAMP(6))) < ?`, c.name, key, c.name, c.maxArchivedSessions).Scan(&admit)
			if err != nil {
				return err
			}
			if !admit {
				return catalogFull
			}
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO bard_directory(cluster_id,entry_key,revision,payload,expires_at)
 VALUES(?,?,?,?,?) ON DUPLICATE KEY UPDATE revision=?,payload=?,expires_at=?`,
			c.name, key, rev, payload, expires, rev, payload, expires)
		if e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE bard_clusters SET revision=? WHERE cluster_id=?", rev, c.name); e != nil {
		return e
	}
	return tx.Commit()
}
func (c *cluster) put(w http.ResponseWriter, r *http.Request, key string, v any) {
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	b, _ := json.Marshal(v)
	if e := c.change(ctx, key, b); e != nil {
		if errors.Is(e, catalogFull) {
			http.Error(w, e.Error(), http.StatusInsufficientStorage)
			return
		}
		http.Error(w, "shared store unavailable", 503)
		return
	}
	api.Reply(w, true)
}
func (c *cluster) version(t string) string {
	if v := c.versions[t]; v != "" {
		return v
	}
	b, _ := json.Marshal([]any{c.policy, t, c.mods[t]})
	v := api.Digest(b)
	c.versions[t] = v
	return v
}

func (s *Registry) apply(key string, value []byte, rev int64, deleted bool) error {
	c := s.shared
	kind, suffix, _ := strings.Cut(key, "/")
	namespace, id, _ := strings.Cut(suffix, "/")
	switch kind {
	case "nodes":
		if !s.accepts(sessionOwner(id), namespace) {
			return nil
		}
		if deleted {
			delete(s.nodes, suffix)
		} else {
			var l lease
			if err := json.Unmarshal(value, &l.Registration); err != nil {
				return err
			}
			s.nodes[suffix] = l
		}
	case "archives":
		if deleted {
			delete(s.saved, suffix)
		} else {
			var m archived
			if err := json.Unmarshal(value, &m); err != nil {
				return err
			}
			if m.Open != s.cfg.Auth.None() {
				return fmt.Errorf("archive auth mode mismatch")
			}
			s.saved[suffix] = m
		}
	default:
		return nil
	}
	if c.mods[namespace] == nil {
		c.mods[namespace] = map[string]int64{}
	}
	if deleted {
		delete(c.mods[namespace], key)
		if len(c.mods[namespace]) == 0 {
			delete(c.mods, namespace)
			delete(s.ages, namespace)
		}
	} else {
		c.mods[namespace][key] = rev
	}
	delete(s.routes, namespace)
	delete(c.versions, namespace)
	return nil
}

type rowChange struct {
	beat  bool
	until int64
	key   string
	rev   int64
	data  []byte
}

// An older cursor could have missed a compacted deletion. Rebuild from the
// same repeatable-read snapshot instead of merging an incomplete delta.
func (c *cluster) needsFullSync(head int64) bool {
	return head < c.cursor || c.tombstoneRevisions > 0 && head-c.cursor > c.tombstoneRevisions
}

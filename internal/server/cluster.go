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
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jobop/bard/internal/api"
)

type cluster struct {
	db           *sql.DB
	name, policy string
	generation   uint64
	cancel       context.CancelFunc
	healthy      atomic.Int64
	cursor       int64
	mods         map[string]map[string]int64
	versions     map[string]string
}

func clientConfig(c api.MySQL) (*mysql.Config, error) {
	if !api.Name.MatchString(c.Cluster) || c.Database == "" || c.User == "" {
		return nil, errors.New("mysql requires cluster, database and user")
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
	// Preserve the original mTLS generation hash during rolling upgrades.
	policy := []any{s.cfg.Nodes, s.cfg.Archives, s.uploadLimit}
	if s.cfg.Auth.None() {
		policy = append(policy, "none")
	}
	if len(s.cfg.TopologyFilters) > 0 {
		policy = append(policy, s.cfg.TopologyFilters)
	}
	data, _ := json.Marshal(policy)
	ctx, cancel := context.WithCancel(context.Background())
	c := &cluster{db: db, name: conf.Cluster, generation: conf.Generation, policy: api.Digest(data), cancel: cancel}
	initial, done := context.WithTimeout(ctx, 6*time.Second)
	defer done()
	if err = c.claim(initial); err != nil {
		cancel()
		db.Close()
		return err
	}
	s.shared = c
	go s.follow(ctx)
	return nil
}
func (s *Registry) Close() {
	if s.shared != nil {
		s.shared.cancel()
		s.shared.db.Close()
	}
}
func (c *cluster) ready() bool { return time.Since(time.Unix(0, c.healthy.Load())) < 8*time.Second }

var mismatch = errors.New("cluster policy mismatch; check config and generation")

func (c *cluster) claim(ctx context.Context) error {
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
// earlier writes commit, even when several replicas update the same topic.
func (c *cluster) change(ctx context.Context, key string, payload []byte) error {
	tx, e := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var rev int64
	e = tx.QueryRowContext(ctx, `SELECT revision FROM bard_clusters WHERE cluster_id=? AND policy_generation=? AND policy_hash=? FOR UPDATE`, c.name, c.generation, c.policy).Scan(&rev)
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
		if n, _ := r.RowsAffected(); n == 0 {
			return nil
		}
	} else {
		live := strings.HasPrefix(key, "nodes/")
		_, e = tx.ExecContext(ctx, `INSERT INTO bard_directory(cluster_id,entry_key,revision,payload,expires_at)
 VALUES(?,?,?,?,IF(?,UTC_TIMESTAMP(6)+INTERVAL 45 SECOND,NULL))
 ON DUPLICATE KEY UPDATE revision=?,payload=?,expires_at=IF(?,UTC_TIMESTAMP(6)+INTERVAL 45 SECOND,NULL)`,
			c.name, key, rev, payload, live, rev, payload, live)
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
		http.Error(w, "shared store unavailable", 503)
		return
	}
	api.Reply(w, true)
}
func (c *cluster) update(w http.ResponseWriter, r *http.Request, n, t string, reg api.Registration) {
	key := "nodes/" + t + "/" + n
	if r.URL.Path == "/register" {
		c.put(w, r, key, reg)
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	// Use database time. Heartbeats never invalidate the topology cache.
	result, e := c.db.ExecContext(ctx, `UPDATE bard_directory d JOIN bard_clusters c ON d.cluster_id=c.cluster_id
 SET d.expires_at=UTC_TIMESTAMP(6)+INTERVAL 45 SECOND
 WHERE d.cluster_id=? AND d.entry_key=? AND d.expires_at>UTC_TIMESTAMP(6) AND c.policy_generation=? AND c.policy_hash=?`, c.name, key, c.generation, c.policy)
	if e != nil {
		http.Error(w, "cannot renew lease", 503)
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		http.Error(w, "register again", 409)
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
	topic, id, _ := strings.Cut(suffix, "/")
	switch kind {
	case "nodes":
		if !s.accepts(id, topic) {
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
	if c.mods[topic] == nil {
		c.mods[topic] = map[string]int64{}
	}
	if deleted {
		delete(c.mods[topic], key)
	} else {
		c.mods[topic][key] = rev
	}
	delete(c.versions, topic)
	return nil
}

type rowChange struct {
	key  string
	rev  int64
	data []byte
}

func (s *Registry) syncDirectory(ctx context.Context, full bool) error {
	c := s.shared
	var expired bool
	if e := c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bard_directory WHERE cluster_id=? AND expires_at<=UTC_TIMESTAMP(6))`, c.name).Scan(&expired); e != nil {
		return e
	}
	if expired {
		if e := c.change(ctx, "", nil); e != nil {
			return e
		}
	}
	// Read the cursor and its rows in the same consistent snapshot.
	tx, e := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var head int64
	e = tx.QueryRowContext(ctx, `SELECT revision FROM bard_clusters WHERE cluster_id=? AND policy_generation=? AND policy_hash=? AND @@global.read_only=0`, c.name, c.generation, c.policy).Scan(&head)
	if errors.Is(e, sql.ErrNoRows) {
		return errors.New("policy mismatch or read-only database")
	}
	if e != nil {
		return e
	}
	if head < c.cursor {
		full = true
	}
	if !full && head == c.cursor {
		return tx.Commit()
	}
	since := c.cursor
	if full {
		since = 0
	}
	rows, e := tx.QueryContext(ctx, `SELECT entry_key,revision,payload FROM bard_directory WHERE cluster_id=? AND revision>?`, c.name, since)
	if e != nil {
		return e
	}
	defer rows.Close()
	var delta []rowChange
	for rows.Next() {
		var row rowChange
		if e = rows.Scan(&row.key, &row.rev, &row.data); e != nil {
			return e
		}
		delta = append(delta, row)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if full {
		s.nodes = map[string]lease{}
		s.saved = map[string]archived{}
		c.mods = map[string]map[string]int64{}
		c.versions = map[string]string{}
	}
	for _, row := range delta {
		if e = s.apply(row.key, row.data, row.rev, row.data == nil); e != nil {
			c.healthy.Store(0)
			return e
		}
	}
	c.cursor = head
	return nil
}
func (s *Registry) follow(parent context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	full := true
	for {
		ctx, stop := context.WithTimeout(parent, 3*time.Second)
		err := s.syncDirectory(ctx, full)
		stop()
		if err != nil {
			s.shared.healthy.Store(0)
			if parent.Err() != nil {
				return
			}
			log.Printf("directory sync: %v", err)
			full = true
		} else {
			s.shared.healthy.Store(time.Now().UnixNano())
			full = false
		}
		select {
		case <-parent.Done():
			return
		case <-ticker.C:
		}
	}
}

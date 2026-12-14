package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jobop/bard/internal/api"
	etcd "go.etcd.io/etcd/client/v3"
)

type cluster struct {
	client         *etcd.Client
	prefix, policy string
	cancel         context.CancelFunc
	healthy        atomic.Int64
	// Protected by Registry.mu. Revisions include the keys, so deletes and
	// cold starts produce the same version on every replica.
	mods     map[string]map[string]int64
	versions map[string]string
}

func clientConfig(c api.Etcd) (etcd.Config, error) {
	cfg := etcd.Config{Endpoints: c.Endpoints, DialTimeout: 3 * time.Second}
	if len(c.Endpoints) == 0 || !api.Name.MatchString(c.Cluster) {
		return cfg, errors.New("etcd requires endpoints and a cluster name")
	}
	for _, ep := range c.Endpoints {
		u, err := url.Parse(ep)
		if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return cfg, errors.New("invalid etcd endpoint")
		}
		if u.Scheme == "https" {
			if c.CA == "" || c.Cert == "" || c.Key == "" {
				return cfg, errors.New("configure dedicated etcd CA, cert and key")
			}
		} else if u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || c.CA != "" || c.Cert != "" || c.Key != "" {
			return cfg, errors.New("plaintext etcd requires loopback")
		}
	}
	if c.CA != "" {
		pem, e := os.ReadFile(c.CA)
		if e != nil {
			return cfg, e
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return cfg, errors.New("invalid etcd CA")
		}
		pair, e := tls.LoadX509KeyPair(c.Cert, c.Key)
		if e != nil {
			return cfg, e
		}
		cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{pair}}
	}
	return cfg, nil
}

// Fence replicas using different ACLs, routing or upload policy.
func (c *cluster) claim(ctx context.Context, generation uint64) error {
	k := c.prefix + "policy"
	got, err := c.client.Get(ctx, k)
	if err != nil {
		return err
	}
	var rev int64
	if len(got.Kvs) > 0 {
		kv := got.Kvs[0]
		rev = kv.ModRevision
		if string(kv.Value) == c.policy {
			return nil
		}
		var old uint64
		if _, err := fmt.Sscanf(string(kv.Value), "%d:", &old); err != nil || generation <= old {
			return errors.New("cluster policy mismatch; check config and generation")
		}
	}
	txn, err := c.client.Txn(ctx).If(etcd.Compare(etcd.ModRevision(k), "=", rev)).Then(etcd.OpPut(k, c.policy)).Else(etcd.OpGet(k)).Commit()
	if err != nil {
		return err
	}
	if !txn.Succeeded {
		rows := txn.Responses[0].GetResponseRange().Kvs
		if len(rows) != 1 || string(rows[0].Value) != c.policy {
			return errors.New("cluster policy changed during startup")
		}
	}
	return nil
}
func (s *Registry) startCluster() error {
	c := s.cfg.Etcd
	config, err := clientConfig(*c)
	if err != nil {
		return err
	}
	if s.cfg.Catalog != "" {
		return errors.New("etcd mode cannot use a local catalog")
	}
	cli, err := etcd.New(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	data, _ := json.Marshal([]any{s.cfg.Nodes, s.cfg.Edges, s.cfg.Archives, s.uploadLimit})
	shared := &cluster{client: cli, prefix: "/bard/" + c.Cluster + "/", policy: fmt.Sprintf("%d:%s", c.Generation, api.Digest(data)), cancel: cancel}
	initCtx, done := context.WithTimeout(ctx, 8*time.Second)
	defer done()
	if err = shared.claim(initCtx, c.Generation); err != nil {
		cancel()
		cli.Close()
		return err
	}
	s.shared = shared
	go s.follow(ctx)
	return nil
}
func (s *Registry) Close() {
	if s.shared != nil {
		s.shared.cancel()
		s.shared.client.Close()
	}
}
func (c *cluster) ready() bool     { return time.Since(time.Unix(0, c.healthy.Load())) < 8*time.Second }
func (c *cluster) guard() etcd.Cmp { return etcd.Compare(etcd.Value(c.prefix+"policy"), "=", c.policy) }
func (c *cluster) put(w http.ResponseWriter, r *http.Request, key string, v any, id etcd.LeaseID) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	b, _ := json.Marshal(v)
	var opts []etcd.OpOption
	if id != 0 {
		opts = append(opts, etcd.WithLease(id))
	}
	res, err := c.client.Txn(ctx).If(c.guard()).Then(etcd.OpPut(c.prefix+key, string(b), opts...)).Commit()
	if err != nil || !res.Succeeded {
		http.Error(w, "shared store unavailable", 503)
		return
	}
	api.Reply(w, true)
}
func (c *cluster) update(w http.ResponseWriter, r *http.Request, n, t string, reg api.Registration) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	key := "nodes/" + t + "/" + n
	if r.URL.Path == "/register" {
		lease, err := c.client.Grant(ctx, 45)
		if err != nil {
			http.Error(w, "cannot grant lease", 503)
			return
		}
		c.put(w, r.WithContext(ctx), key, reg, lease.ID)
		return
	}
	res, err := c.client.Txn(ctx).If(c.guard()).Then(etcd.OpGet(c.prefix+key, etcd.WithKeysOnly())).Commit()
	if err != nil || !res.Succeeded {
		http.Error(w, "cannot read lease", 503)
		return
	}
	keys := res.Responses[0].GetResponseRange().Kvs
	if len(keys) == 0 {
		http.Error(w, "register again", 409)
		return
	}
	if _, err = c.client.KeepAliveOnce(ctx, etcd.LeaseID(keys[0].Lease)); err != nil {
		http.Error(w, "cannot renew lease", 503)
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

func (s *Registry) follow(ctx context.Context) {
	for ctx.Err() == nil {
		err := s.watch(ctx)
		s.shared.healthy.Store(0)
		if ctx.Err() != nil {
			return
		}
		log.Printf("registry cache resync: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s *Registry) apply(key string, value []byte, rev int64, deleted bool) error {
	c := s.shared
	key = strings.TrimPrefix(key, c.prefix)
	if key == "policy" {
		if deleted || string(value) != c.policy {
			return errors.New("replica policy is obsolete")
		}
		return nil
	}
	kind, suffix, _ := strings.Cut(key, "/")
	topic, id, _ := strings.Cut(suffix, "/")
	switch kind {
	case "nodes":
		if s.cfg.Nodes[id] != topic {
			return nil
		}
		if deleted {
			delete(s.nodes, id)
		} else {
			var l lease
			if err := json.Unmarshal(value, &l.Registration); err != nil {
				return err
			}
			s.nodes[id] = l
		}
	case "archives":
		if deleted {
			delete(s.saved, suffix)
		} else {
			var m api.Meta
			if err := json.Unmarshal(value, &m); err != nil {
				return err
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

// Start at snapshot revision + 1 to cover writes racing with startup.
// A canceled or compacted watch rebuilds the entire local view.
func (s *Registry) watch(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	c := s.shared
	initial, stop := context.WithTimeout(ctx, 5*time.Second)
	res, err := c.client.Txn(initial).If(c.guard()).Then(etcd.OpGet(c.prefix, etcd.WithPrefix())).Commit()
	stop()
	if err != nil {
		return err
	}
	if !res.Succeeded {
		return errors.New("policy fence rejected replica")
	}
	s.mu.Lock()
	s.nodes = map[string]lease{}
	s.saved = map[string]api.Meta{}
	c.mods = map[string]map[string]int64{}
	c.versions = map[string]string{}
	for _, kv := range res.Responses[0].GetResponseRange().Kvs {
		if err = s.apply(string(kv.Key), kv.Value, kv.ModRevision, false); err != nil {
			break
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	applied := res.Header.Revision
	stream := c.client.Watch(etcd.WithRequireLeader(ctx), c.prefix, etcd.WithPrefix(), etcd.WithRev(applied+1))
	c.healthy.Store(time.Now().UnixNano())
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var target int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if !c.ready() {
				return errors.New("watch behind quorum")
			}
			// One quorum probe per replica, not per discovery request.
			probe, done := context.WithTimeout(ctx, 2*time.Second)
			got, e := c.client.Get(probe, c.prefix+"policy")
			if e == nil && (len(got.Kvs) != 1 || string(got.Kvs[0].Value) != c.policy) {
				e = errors.New("policy changed")
			}
			if e == nil && target == 0 {
				target = got.Header.Revision
				if applied < target {
					e = c.client.RequestProgress(probe)
				}
			}
			done()
			if e != nil {
				return e
			}
		case batch, ok := <-stream:
			if !ok {
				return errors.New("watch closed")
			}
			if batch.Err() != nil {
				return batch.Err()
			}
			s.mu.Lock()
			for _, ev := range batch.Events {
				if err = s.apply(string(ev.Kv.Key), ev.Kv.Value, ev.Kv.ModRevision, ev.Type == etcd.EventTypeDelete); err != nil {
					break
				}
			}
			s.mu.Unlock()
			if err != nil {
				return err
			}
			applied = batch.Header.Revision
		}
		if target > 0 && applied >= target {
			c.healthy.Store(time.Now().UnixNano())
			target = 0
		}
	}
}

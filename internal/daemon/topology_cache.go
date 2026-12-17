package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jobop/bard/internal/api"
)

const maxCheckpoint = api.MaxTopology + (1 << 20)

// Only the already filtered, node-specific directory goes into this cache.
// The local observation checkpoint remains an independent source of truth.
type topologyCache struct {
	Scope   string
	Fetched time.Time
	Graph   api.Graph
}

func (d *Daemon) RecoverTopology(path string) error {
	c := d.lib.cfg
	scope := []any{"directory-v3-hb-parents", c.SubscriptionMode, c.Node, c.Namespace, c.Auth, addresses(c), c.Archive, c.TopologyPostprocessors, c.AutoPublish, c.Sessions}
	for _, name := range []string{c.CA, c.Cert} {
		if name != "" {
			raw, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			scope = append(scope, api.Digest(raw))
		}
	}
	encoded, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	d.topologyPath, d.checkpointKey = path, api.Digest(encoded)
	if d.post.RowLocal() {
		if err := d.openIndex(path + ".db"); err != nil {
			return err
		}
		if d.indexed {
			return nil
		}
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > maxCheckpoint {
		return errors.New("invalid topology cache file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var saved topologyCache
	if err = json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	if saved.Scope != d.checkpointKey {
		return nil
	}
	g := saved.Graph
	if g.Unchanged || g.Version == "" || saved.Fetched.IsZero() || saved.Fetched.After(time.Now()) || g.RetentionSeconds < 1 || g.RetentionSeconds > 31536000 {
		return errors.New("invalid topology cache metadata")
	}
	if time.Since(saved.Fetched) >= time.Duration(g.RetentionSeconds)*time.Second {
		return nil
	}
	d.graph, _ = g.Active(time.Now().Unix())
	d.fetched = saved.Fetched
	d.failed = true
	return nil
}

func (d *Daemon) saveTopology(g api.Graph, at time.Time) error {
	if d.topologyPath == "" {
		return nil
	}
	dir := filepath.Dir(d.topologyPath)
	f, err := os.CreateTemp(dir, ".bard-topology-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(topologyCache{d.checkpointKey, at, g})
	if err == nil {
		info, statErr := f.Stat()
		if statErr != nil {
			err = statErr
		} else if info.Size() > maxCheckpoint {
			err = errors.New("topology checkpoint too large")
		} else {
			err = f.Sync()
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), d.topologyPath); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

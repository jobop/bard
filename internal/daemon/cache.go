package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

// The cache is disposable only when the operator explicitly enables expiry.
// Never touch native sessions, arbitrary directory entries or in-flight writes.
func cacheEntry(name string) bool {
	id, ok := strings.CutSuffix(name, ".snapshot")
	return ok && api.Version.MatchString(strings.TrimSuffix(id, ".ttl"))
}

// Call under cacheMu. The quota applies to committed files in this daemon's
// private directory. A replacement gets credit for the old file's size.
func (d *Daemon) admitCache(path string, size int64) error {
	c := d.lib.cfg
	if c.CacheMaxBytes == 0 && c.CacheMaxFiles == 0 {
		return nil
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	count := 1
	for _, entry := range entries {
		if entry.Name() == filepath.Base(path) || !cacheEntry(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		count++
	}
	if c.CacheMaxBytes > 0 && size > c.CacheMaxBytes || c.CacheMaxFiles > 0 && count > c.CacheMaxFiles {
		return fmt.Errorf("snapshot cache quota exceeded: %d bytes, %d files", size, count)
	}
	return nil
}

// Suppress sweeping while any striped fetch lock is held. An agent may read
// the path after a fetch, so the retention interval starts at the last fetch.
func (d *Daemon) expireCache(now time.Time) error {
	c := d.lib.cfg

	for i := range d.fetchLocks {
		if !d.fetchLocks[i].TryLock() {
			return nil
		}
		defer d.fetchLocks[i].Unlock()
	}
	dir := c.CacheDir
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !privateCache(dir, st) {
		return fmt.Errorf("cache directory must be private")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	cutoff := now.Add(-time.Duration(c.CacheIdleSeconds) * time.Second)
	for _, e := range entries {
		if !cacheEntry(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		limit := cutoff
		if strings.HasSuffix(e.Name(), ".ttl.snapshot") {
			limit = now
		} else if c.CacheIdleSeconds <= 0 {
			continue
		}
		if !localfs.Private(filepath.Join(dir, e.Name()), info) || info.ModTime().After(limit) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

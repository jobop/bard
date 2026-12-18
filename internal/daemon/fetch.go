package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

type File struct {
	Session        string `json:"session"`
	Version        string `json:"version"`
	Path           string `json:"path"`
	Harness        string `json:"harness"`
	HarnessVersion string `json:"harnessVersion,omitempty"`
	Provider       string `json:"provider"`
	Format         string `json:"format"`
	Size           int64  `json:"size"`
	Cached         bool   `json:"cached"`
}

func privateCache(dir string, st os.FileInfo) bool {
	return st != nil && st.IsDir() && localfs.Private(dir, st)
}

func (d *Daemon) fetch(q api.Query) (File, error) {
	var out File
	if !api.ValidID(q.Session) || q.Version != "" && !api.Version.MatchString(q.Version) {
		return out, fmt.Errorf("invalid session or version")
	}
	c := d.lib.cfg
	// Reclaim expired files on demand. Individual reads always check the deadline.
	now := time.Now()
	if prev := d.cacheSweep.Load(); c.CacheDir != "" && now.Unix() > prev && d.cacheSweep.CompareAndSwap(prev, now.Unix()) {
		if err := d.expireCache(now); err != nil {
			return out, err
		}
	}
	// Serialize selection and replacement for a session without retaining a lock per ID.
	key := sha256.Sum256([]byte(c.Namespace + "/" + c.Node + "/" + q.Session))
	lock := &d.fetchLocks[int(key[0])%len(d.fetchLocks)]
	lock.Lock()
	defer lock.Unlock()
	var m api.Meta
	{
		meta, ok, readErr := d.lookupSession(q.Session)
		if readErr != nil {
			return out, readErr
		}
		if !ok && c.SubscriptionMode == "related" && d.control != nil && (c.Server != "" || len(c.Servers) > 0) {
			view, err := d.lookupRemote(q.Session, false)
			if err != nil {
				return out, err
			}
			meta, ok = view.Sessions[q.Session]
		}
		if !ok {
			return out, fmt.Errorf("session missing from topology cache")
		}
		if !meta.Readable {
			return out, fmt.Errorf("access denied")
		}
		m = meta
		if q.Version != "" && q.Version != m.Version {
			return out, fmt.Errorf("stale version")
		}
		if m.Address == "" || (m.Retrieval != "http" && (m.Retrieval != d.archiveMethod() || m.Address != c.StoreAddress)) {
			return out, fmt.Errorf("untrusted session store")
		}
	}
	if m.Expired(time.Now().Unix()) {
		return out, fmt.Errorf("session expired")
	}
	if !m.Valid() {
		return out, fmt.Errorf("invalid snapshot metadata")
	}
	if m.Format == "" {
		m.Format = "visible-json"
	}
	dir, e := filepath.Abs(c.CacheDir)
	if e != nil {
		return out, e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return out, e
	}
	st, e := os.Lstat(dir)
	if e != nil || !privateCache(dir, st) {
		return out, fmt.Errorf("cache directory must be private")
	}
	// A later fetch must not change a path returned for an explicit digest.
	// The normal, unversioned cache remains one replaceable file per session.
	other := sha256.Sum256(append(key[:], m.Version...))
	if q.Version != "" {
		key, other = other, key
	}
	suffix := ".snapshot"
	if m.ExpiresAt > 0 {
		suffix = ".ttl.snapshot"
	}
	out = File{Session: q.Session, Version: m.Version, Harness: m.Provider, HarnessVersion: m.HarnessVersion, Provider: m.Provider, Format: m.Format, Path: filepath.Join(dir, fmt.Sprintf("%x%s", key, suffix))}
	out.Size, out.Cached = validCache(out.Path, m)
	// A cache hit still requires remote authorization. Reuse bytes across
	// versioned and latest reads only after the source confirms the ETag.
	var reuse *os.File
	if !out.Cached {
		alt := filepath.Join(dir, fmt.Sprintf("%x%s", other, suffix))
		if _, ok := validCache(alt, m); ok {
			if f, err := os.Open(alt); err == nil {
				reuse = f
				defer f.Close()
			}
		}
	}
	touch := func() (File, error) {
		if e := d.cacheDeadline(out.Path, m); e != nil {
			return File{}, e
		}
		return out, nil
	}
	var body io.Reader
	{
		reader, err := d.download(q.Session, m, out.Cached || reuse != nil)
		if err != nil {
			return File{}, err
		}
		if reader == nil {
			if out.Cached {
				return touch()
			}
			if reuse == nil {
				return File{}, fmt.Errorf("unexpected cache confirmation")
			}
			out.Size, e = d.saveCache(out.Path, m, reuse)
			out.Cached = e == nil
			return out, e
		}
		defer reader.Close()
		body = reader
	}
	out.Cached = false
	out.Size, e = d.saveCache(out.Path, m, body)
	return out, e
}

func validCache(path string, m api.Meta) (int64, bool) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || !localfs.Private(path, st) || st.Size() > api.MaxFile {
		return 0, false
	}
	if strings.HasSuffix(path, ".ttl.snapshot") && st.ModTime().Unix() <= time.Now().Unix() {
		return 0, false
	}
	f, e := os.Open(path)
	if e != nil {
		return 0, false
	}
	defer f.Close()
	n, e := verify(io.Discard, f, m)
	return n, e == nil
}
func verify(dst io.Writer, r io.Reader, m api.Meta) (int64, error) {
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(dst, h), io.LimitReader(r, api.MaxFile+1))
	if e != nil {
		return 0, e
	}
	if n > api.MaxFile || m.Size > 0 && int64(m.Size) != n || fmt.Sprintf("%x", h.Sum(nil)) != m.Version {
		return 0, fmt.Errorf("snapshot integrity check failed")
	}
	return n, nil
}
func (d *Daemon) saveCache(path string, m api.Meta, r io.Reader) (int64, error) {
	f, e := os.CreateTemp(filepath.Dir(path), ".fetch-*")
	if e != nil {
		return 0, e
	}
	defer os.Remove(f.Name())
	n, e := verify(f, r, m)
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return 0, e
	}
	if e = d.cacheDeadline(f.Name(), m); e != nil {
		return 0, e
	}
	if d.lib.cfg.CacheMaxFiles != 0 || d.lib.cfg.CacheMaxBytes != 0 {
		d.cacheMu.Lock()
		defer d.cacheMu.Unlock()
		if err := d.admitCache(path, n); err != nil {
			return 0, err
		}
	}
	return n, os.Rename(f.Name(), path)
}

// For managed .ttl.snapshot files the mtime encodes the absolute removal
// deadline. Set it before rename, without an additional crash-prone sidecar.
func (d *Daemon) cacheDeadline(path string, m api.Meta) error {
	now := time.Now()
	at := now
	if m.ExpiresAt > 0 {
		if m.Expired(now.Unix()) {
			return fmt.Errorf("session expired")
		}
		at = time.Unix(m.ExpiresAt, 0)
		if idle := d.lib.cfg.CacheIdleSeconds; idle > 0 && now.Unix()+idle < m.ExpiresAt {
			at = time.Unix(now.Unix()+idle, 0)
		}
	} else if d.lib.cfg.CacheIdleSeconds == 0 {
		return nil
	}
	return os.Chtimes(path, now, at)
}

// A cache hit still needs authorization by the configured Session Store.
func (d *Daemon) download(id string, m api.Meta, cached bool) (io.ReadCloser, error) {
	if m.Retrieval == "s3" && d.objects != nil && m.S3Blob {
		// Content-addressed blobs have no mutable ACL. Recheck even on a cache hit.
		// The local view has already authorized m, including whole-graph filters.
		g, err := d.registryView(id, false)
		if err != nil {
			return nil, err
		}
		current := g.Sessions[id]
		if !current.Readable || !current.S3Blob || current.Address != m.Address || current.Version != m.Version || current.Revision != m.Revision || current.Expired(time.Now().Unix()) {
			return nil, fmt.Errorf("stale or denied S3 publication")
		}
		if cached {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		data, err := d.readBlob(ctx, id, current)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	if m.Retrieval != "http" && d.objects != nil {
		data, err := d.readObject(context.Background(), id, m.Version, cached, 8*time.Second)
		if err != nil || data == nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	c := d.lib.cfg
	base, client := c.StoreURL(), d.storeClient
	if strings.Contains(m.Address, "://") {
		u, err := api.HTTPBase(m.Address)
		if err != nil {
			return nil, err
		}
		if u.String() != base {
			// The registry client carries only namespace and publisher labels.
			// Never forward a locally configured Store credential to another URL.
			base, client = u.String(), d.control
		}
	} else if c.StoreAddress != m.Address || d.archiveMethod() != "http" {
		return nil, fmt.Errorf("missing Store scheme and no matching local endpoint")
	}
	tag := strconv.Quote(m.Version)
	req, err := http.NewRequest("GET", base+api.Files+id+"?version="+m.Version, nil)
	if err != nil {
		return nil, err
	}
	if cached {
		req.Header.Set("If-None-Match", tag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 200 && resp.Header.Get("ETag") == tag {
		return resp.Body, nil
	}
	resp.Body.Close()
	if resp.StatusCode == 304 && cached && resp.Header.Get("ETag") == tag {
		return nil, nil
	}
	if resp.StatusCode == 409 {
		return nil, fmt.Errorf("stale version: wait for topology refresh and retry")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("fetch failed: %s", resp.Status)
	}
	return nil, fmt.Errorf("unexpected snapshot version")
}

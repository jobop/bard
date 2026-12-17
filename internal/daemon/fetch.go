package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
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

func privateCache(st os.FileInfo) bool {
	return st != nil && st.IsDir() && st.Mode().Perm()&077 == 0 && int(st.Sys().(*syscall.Stat_t).Uid) == os.Getuid()
}

func (d *Daemon) fetch(q api.Query) (File, error) {
	var out File
	if !api.ValidID(q.Session) || q.Version != "" && !api.Version.MatchString(q.Version) {
		return out, fmt.Errorf("invalid session or version")
	}
	c := d.lib.cfg
	// Serialize selection and replacement for a session without retaining a lock per ID.
	key := sha256.Sum256([]byte(c.Namespace + "/" + c.Node + "/" + q.Session))
	lock := &d.fetchLocks[int(key[0])%len(d.fetchLocks)]
	lock.Lock()
	defer lock.Unlock()
	owner, _, _ := strings.Cut(q.Session, "/")
	var local *snapshot
	var m api.Meta
	if owner == c.Node {
		d.lib.RLock()
		_, present := d.lib.items[q.Session]
		d.lib.RUnlock()
		if present {
			item, e := d.lib.open(owner, q)
			if e != nil {
				return out, e
			}
			local = item
			m = item.meta
		}
	}
	if local == nil {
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
		if m.Retrieval == "http" || m.Retrieval == "s3" {
			if m.Retrieval != d.archiveMethod() || m.Address == "" || m.Address != c.Archive {
				return out, fmt.Errorf("untrusted archive endpoint")
			}
			owner = "archive"
		} else if m.Retrieval != "daemon" {
			return out, fmt.Errorf("unknown retrieval method")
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
	if e != nil || !privateCache(st) {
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
	if !out.Cached && local == nil {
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
	if local != nil {
		if out.Cached {
			return touch()
		}
		body = bytes.NewReader(local.data)
	} else {
		reader, err := d.download(owner, q.Session, m, out.Cached || reuse != nil)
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
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&077 != 0 || st.Size() > api.MaxFile {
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

// A nil reader confirms a previously verified cache entry. Only transport
// failures and missing objects allow a retry against the matching live copy.
func (d *Daemon) download(peer, id string, m api.Meta, cached bool) (io.ReadCloser, error) {
	fallback := m.LiveAddress != "" && (m.Retrieval == "http" || m.Retrieval == "s3")
	wait := 8 * time.Second
	if fallback {
		wait = 3 * time.Second
	}
	if m.Retrieval == "s3" {
		data, err := d.readObject(context.Background(), id, m.Version, cached, wait)
		if err == nil {
			if data == nil {
				return nil, nil
			}
			return io.NopCloser(bytes.NewReader(data)), nil
		}
		var status *api.HTTPError
		if !fallback || !errors.As(err, &status) || status.Status != 404 && status.Status < 500 {
			return nil, err
		}
		peer, _, _ = strings.Cut(id, "/")
		m.Address = m.LiveAddress
		wait, fallback = 5*time.Second, false
	}
	c := d.lib.cfg
	tag := strconv.Quote(m.Version)
	get := func(peer, addr string, timeout time.Duration) (*http.Response, error) {
		cl, ok := d.peers.Load(peer)
		if !ok {
			cl, _ = d.peers.LoadOrStore(peer, identity.ClientFor(c, d.tls, peer+"."+c.Namespace))
		}
		req, err := http.NewRequest("GET", c.Auth.Scheme()+addr+api.Files+id+"?version="+m.Version, nil)
		if err != nil {
			return nil, err
		}
		if cached {
			req.Header.Set("If-None-Match", tag)
		}
		client := *cl.(*http.Client)
		client.Timeout = timeout
		return client.Do(req)
	}
	resp, err := get(peer, m.Address, wait)
	if fallback && (err != nil || resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound) {
		if resp != nil {
			resp.Body.Close()
		}
		peer, _, _ = strings.Cut(id, "/")
		resp, err = get(peer, m.LiveAddress, 5*time.Second)
	}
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

package daemon

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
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

func (d *Daemon) fetch(q api.Query) (File, error) {
	var out File
	if !api.ValidID(q.Session) || q.Version != "" && !api.Version.MatchString(q.Version) {
		return out, fmt.Errorf("invalid session or version")
	}
	c := d.lib.cfg
	// Serialize selection and replacement for a session without retaining a lock per ID.
	key := sha256.Sum256([]byte(c.Topic + "/" + c.Node + "/" + q.Session))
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
			item, e := d.lib.read(owner, q)
			if e != nil {
				return out, e
			}
			local = item
			m = item.meta
		}
	}
	if local == nil {
		d.mu.Lock()
		meta, ok := d.graph.Sessions[q.Session]
		d.mu.Unlock()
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
		if m.Retrieval == "http" {
			if m.Address == "" || m.Address != c.Archive {
				return out, fmt.Errorf("untrusted archive endpoint")
			}
			owner = "archive"
		} else if m.Retrieval != "daemon" {
			return out, fmt.Errorf("unknown retrieval method")
		}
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
	if e != nil || !st.IsDir() || st.Mode().Perm()&077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return out, fmt.Errorf("cache directory must be private")
	}
	out = File{Session: q.Session, Version: m.Version, Harness: m.Provider, HarnessVersion: m.HarnessVersion, Provider: m.Provider, Format: m.Format, Path: filepath.Join(dir, fmt.Sprintf("%x.snapshot", key))}
	out.Size, out.Cached = validCache(out.Path, m)
	var body io.Reader
	if local != nil {
		if out.Cached {
			return out, nil
		}
		body = bytes.NewReader(local.data)
	} else {
		cl, ok := d.peers.Load(owner)
		if !ok {
			client := identity.ClientFor(c, d.tls, owner+"."+c.Topic)
			client.Timeout = 90 * time.Second
			cl, _ = d.peers.LoadOrStore(owner, client)
		}
		req, err := http.NewRequest("GET", c.Auth.Scheme()+m.Address+api.Files+q.Session+"?version="+m.Version, nil)
		if err != nil {
			return File{}, err
		}
		tag := strconv.Quote(m.Version)
		if out.Cached {
			req.Header.Set("If-None-Match", tag)
		}
		resp, err := cl.(*http.Client).Do(req)
		if err != nil {
			return File{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == 304 && out.Cached && resp.Header.Get("ETag") == tag {
			return out, nil
		}
		if resp.StatusCode == http.StatusConflict {
			return File{}, fmt.Errorf("stale version: wait for topology refresh and retry")
		}
		if resp.StatusCode != 200 {
			return File{}, fmt.Errorf("fetch failed: %s", resp.Status)
		}
		if resp.Header.Get("ETag") != tag {
			return File{}, fmt.Errorf("unexpected snapshot version")
		}
		body = resp.Body
	}
	out.Cached = false
	out.Size, e = saveFile(out.Path, m, body)
	return out, e
}

func validCache(path string, m api.Meta) (int64, bool) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&077 != 0 || st.Size() > api.MaxFile {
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
func saveFile(path string, m api.Meta, r io.Reader) (int64, error) {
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
	return n, os.Rename(f.Name(), path)
}

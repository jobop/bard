package archive

import (
	"container/list"
	"context"
	"database/sql/driver"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jobop/bard/internal/api"
)

// The cache is private to one Store. Healthy reads always use the policy
// and the set of live versions returned by the shared index.
const (
	indexCacheBytes   = 64 << 20
	indexCacheEntries = 1024
	offlineWindow     = 30 * time.Second
)

type bodyKey struct{ key, version string }
type cachedBody struct {
	k       bodyKey
	doc     stored
	checked time.Time
	expires int64
}
type indexCache struct {
	mu      sync.Mutex
	used    int
	entries map[bodyKey]*list.Element
	lru     list.List
}

func (c *indexCache) drop(e *list.Element) {
	b := e.Value.(*cachedBody)
	delete(c.entries, b.k)
	c.used -= len(b.doc.Data)
	c.lru.Remove(e)
}

// Call only with verified, immutable bytes after a committed PUT or live GET.
// Offline hits never extend the grace period or the Session deadline.
func (c *indexCache) remember(key string, doc stored, head api.Meta, checked time.Time) {
	if len(doc.Data) == 0 || len(doc.Data) > indexCacheBytes {
		return
	}
	k := bodyKey{key, doc.Meta.Version}
	doc.Meta.StoreBase = nil
	entry := &cachedBody{k, doc, checked, min(head.ExpiresAt, doc.Meta.ExpiresAt)}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[bodyKey]*list.Element)
	}
	if old := c.entries[k]; old != nil {
		if old.Value.(*cachedBody).checked.After(checked) {
			return
		}
		c.drop(old)
	}
	c.entries[k] = c.lru.PushFront(entry)
	c.used += len(doc.Data)
	for c.used > indexCacheBytes || c.lru.Len() > indexCacheEntries {
		c.drop(c.lru.Back())
	}
}

func (c *indexCache) lookup(key, version string, offline bool) (stored, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[bodyKey{key, version}]
	if e == nil {
		return stored{}, false
	}
	b := e.Value.(*cachedBody)
	if time.Now().Unix() >= b.expires {
		c.drop(e)
		return stored{}, false
	}
	if offline && time.Since(b.checked) >= offlineWindow {
		return stored{}, false
	}
	c.lru.MoveToFront(e)
	return b.doc, true
}

var errIndexOffline = errors.New("Session index unavailable")

func indexError(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) {
		switch dbErr.Number {
		case 1040, 1053, 1792, 2006, 2013:
			return errIndexOffline
		case 1290:
			if strings.Contains(strings.ToLower(dbErr.Message), "read-only") {
				return errIndexOffline
			}
		}
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, mysql.ErrInvalidConn) || errors.Is(err, context.DeadlineExceeded) {
		return errIndexOffline
	}
	return err
}

// Only the external version-pinned GET can degrade. No unversioned GET,
// read-modify-write, ACL-dependent reader or write receipt may use this path.
func (s Service) offlineBody(node, id, version string) (stored, bool) {
	store, ok := s.Store.(*indexedStore)
	if !ok || !api.Version.MatchString(version) || (!s.Auth.None() && !strings.HasPrefix(id, node+"/")) {
		return stored{}, false
	}
	doc, ok := store.cache.lookup(s.objectKey(s.Namespace, id), version, true)
	if !ok {
		return stored{}, false
	}
	doc, err := s.checkDocument(node, id, doc)
	return doc, err == nil
}

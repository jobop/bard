// Package archive serves authenticated snapshots independently of the registry.
package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

const maxBody = 96 << 20

var quotaExceeded = errors.New("memory archive quota exceeded")
var oversized = errors.New("object exceeds limit")
var ErrMissing = errors.New("missing snapshot")

type Store interface {
	Put(context.Context, string, []byte, api.Meta) error
	Get(context.Context, string) ([]byte, error)
}
type pinned struct {
	data    []byte
	version string
	expires int64
}
type memory struct {
	previous       map[string]pinned
	mu             sync.RWMutex
	revisions      map[string]api.Meta
	expires        map[string]int64
	entries        map[string][]byte
	used, maxBytes int64
	maxSessions    int
}

func (m *memory) Put(_ context.Context, k string, b []byte, meta api.Meta) error {
	return m.write(k, b, meta, false)
}
func (m *memory) putVersion(ctx context.Context, k string, doc stored) error {
	b, err := json.Marshal(doc)
	if err != nil || len(b) > maxBody {
		return failure(413, "snapshot too large")
	}
	return m.write(k, b, doc.Meta, true)
}
func (m *memory) write(k string, b []byte, meta api.Meta, keep bool) error {
	until := meta.ExpiresAt
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweep(time.Now().Unix())
	if meta.StoreConflict(m.revisions[k]) {
		return ErrConflict
	}
	old, exists := m.entries[k]
	var pin pinned
	if keep && exists && m.revisions[k].Version != meta.Version {
		pin = pinned{old, m.revisions[k].Version, m.expires[k]}
	}
	next := m.used - int64(len(old)+len(m.previous[k].data)) + int64(len(b)+len(pin.data))
	if m.maxBytes > 0 && next > m.maxBytes || !exists && m.maxSessions > 0 && len(m.entries) >= m.maxSessions {
		return quotaExceeded
	}
	if m.revisions == nil {
		m.revisions = map[string]api.Meta{}
	}
	if pin.data != nil {
		if m.previous == nil {
			m.previous = make(map[string]pinned)
		}
		m.previous[k] = pin
	} else {
		delete(m.previous, k)
	}
	meta.StoreBase = nil
	meta.Readers = append([]string(nil), meta.Readers...)
	m.revisions[k] = meta
	m.used = next
	m.entries[k] = b
	if until > 0 {
		m.expires[k] = until
	} else {
		delete(m.expires, k)
	}
	return nil
}
func (m *memory) Get(_ context.Context, k string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if until := m.expires[k]; until > 0 && until <= time.Now().Unix() {
		m.sweep(time.Now().Unix())
	}
	b, ok := m.entries[k]
	if !ok || m.expires[k] > 0 && m.expires[k] <= time.Now().Unix() {
		return nil, ErrMissing
	}
	return b, nil
}

func (m *memory) getVersion(ctx context.Context, k, version string) (stored, api.Meta, error) {
	m.mu.Lock()
	now := time.Now().Unix()
	if m.expires[k] > 0 && m.expires[k] <= now {
		m.sweep(now)
	}
	b, ok := m.entries[k]
	head := m.revisions[k]
	if ok && version != "" && version != head.Version {
		pin := m.previous[k]
		if pin.version == version {
			b = pin.data
		} else {
			b = nil
		}
	}
	m.mu.Unlock()
	var doc stored
	if !ok {
		return doc, head, ErrMissing
	}
	if b == nil {
		return doc, head, nil
	}
	if json.Unmarshal(b, &doc) != nil {
		return doc, head, failure(422, "invalid archive object")
	}
	return doc, head, nil
}

type objectStore struct {
	client *minio.Client
	bucket string
}

func (s objectStore) Get(ctx context.Context, key string) ([]byte, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, maxBody+1))
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil, ErrMissing
	}
	if len(data) > maxBody {
		return nil, oversized
	}
	return data, err
}
func Open(c api.Storage) (Store, error) {
	switch c.Type {
	case "file":
		return openFile(c.Path)
	case "memory":
		if c.MaxBytes < 0 || c.MaxSessions < 0 {
			return nil, errors.New("invalid memory archive quota")
		}
		return &memory{expires: map[string]int64{}, entries: map[string][]byte{}, maxBytes: c.MaxBytes, maxSessions: c.MaxSessions}, nil
	case "s3":
		if c.MaxBytes != 0 || c.MaxSessions != 0 {
			return nil, errors.New("configure S3 quotas on the bucket, not the memory store")
		}
		if c.Endpoint == "" || s3utils.CheckValidBucketName(c.Bucket) != nil {
			return nil, errors.New("invalid or missing S3 bucket or endpoint")
		}
		if c.Insecure {
			host, _, _ := net.SplitHostPort(c.Endpoint)
			if !net.ParseIP(host).IsLoopback() {
				return nil, errors.New("plaintext S3 only allowed on loopback")
			}
		}
		key, secret := os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY")
		if key == "" || secret == "" {
			return nil, errors.New("missing S3 credentials")
		}
		cl, err := minio.New(c.Endpoint, &minio.Options{Region: c.Region, Secure: !c.Insecure, Creds: credentials.NewStaticV4(key, secret, os.Getenv("AWS_SESSION_TOKEN"))})
		if err != nil {
			return nil, err
		}
		return objectStore{cl, c.Bucket}, nil
	default:
		return nil, fmt.Errorf("unsupported storage %q", c.Type)
	}
}

// Called under the write lock. Admission immediately reclaims expired slots.
func (m *memory) sweep(now int64) {
	for key, pin := range m.previous {
		if pin.expires > 0 && pin.expires <= now {
			m.used -= int64(len(pin.data))
			delete(m.previous, key)
		}
	}
	for key, at := range m.expires {
		if at <= now {
			m.used -= int64(len(m.entries[key]) + len(m.previous[key].data))
			delete(m.previous, key)
			delete(m.entries, key)
			delete(m.revisions, key)
			delete(m.expires, key)
		}
	}
}

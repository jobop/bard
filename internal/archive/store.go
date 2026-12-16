// Package archive serves authenticated snapshots independently of the registry.
package archive

import (
	"bytes"
	"context"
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
var missing = errors.New("missing snapshot")

type Store interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
}
type memory struct {
	mu             sync.RWMutex
	expires        map[string]int64
	entries        map[string][]byte
	used, maxBytes int64
	maxSessions    int
}

func (m *memory) Put(_ context.Context, k string, b []byte) error {
	return m.put(k, b, 0)
}
func (m *memory) put(k string, b []byte, until int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweep(time.Now().Unix())
	old, exists := m.entries[k]
	next := m.used - int64(len(old)) + int64(len(b))
	if m.maxBytes > 0 && next > m.maxBytes || !exists && m.maxSessions > 0 && len(m.entries) >= m.maxSessions {
		return quotaExceeded
	}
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.entries[k]
	if !ok || m.expires[k] > 0 && m.expires[k] <= time.Now().Unix() {
		return nil, missing
	}
	return b, nil
}

type objectStore struct {
	client *minio.Client
	bucket string
}

func (s objectStore) Put(ctx context.Context, key string, b []byte) error {
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(b), int64(len(b)), minio.PutObjectOptions{ContentType: "application/json", DisableMultipart: true})
	return err
}
func (s objectStore) Get(ctx context.Context, key string) ([]byte, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, maxBody+1))
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil, missing
	}
	if len(data) > maxBody {
		return nil, oversized
	}
	return data, err
}
func Open(c api.Storage) (Store, error) {
	switch c.Type {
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
	for key, at := range m.expires {
		if at <= now {
			m.used -= int64(len(m.entries[key]))
			delete(m.entries, key)
			delete(m.expires, key)
		}
	}
}
func SweepMemory(ctx context.Context, store Store) {
	m, ok := store.(*memory)
	if !ok {
		return
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			m.mu.Lock()
			m.sweep(now.Unix())
			m.mu.Unlock()
		}
	}
}

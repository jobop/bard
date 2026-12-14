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

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const maxBody = 96 << 20

var missing = errors.New("missing snapshot")

type Store interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
}
type memory struct {
	mu      sync.RWMutex
	entries map[string][]byte
}

func (m *memory) Put(_ context.Context, k string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[k] = b
	return nil
}
func (m *memory) Get(_ context.Context, k string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.entries[k]
	if !ok {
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
		return nil, errors.New("object exceeds limit")
	}
	return data, err
}
func Open(c api.Storage) (Store, error) {
	switch c.Type {
	case "memory":
		return &memory{entries: map[string][]byte{}}, nil
	case "s3":
		if c.Insecure {
			host, _, _ := net.SplitHostPort(c.Endpoint)
			if !net.ParseIP(host).IsLoopback() {
				return nil, errors.New("plaintext S3 only allowed on loopback")
			}
		}
		key, secret := os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY")
		if key == "" || secret == "" || c.Bucket == "" {
			return nil, errors.New("missing S3 credentials or bucket")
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

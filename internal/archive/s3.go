package archive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
)

// A cache hit still requires current read authorization. Keep a small policy
// in S3 user metadata. Large ACLs and older objects fall back to a full GET.
type readPolicy struct {
	Version   string
	ExpiresAt int64
	Readers   []string
}

func (s objectStore) putSnapshot(ctx context.Context, key string, data []byte, m api.Meta) error {
	policy, _ := json.Marshal(readPolicy{m.Version, m.ExpiresAt, m.Readers})
	opts := minio.PutObjectOptions{ContentType: "application/json", DisableMultipart: true}
	if len(policy) <= 1400 {
		opts.UserMetadata = map[string]string{"Bard-Policy": base64.RawURLEncoding.EncodeToString(policy)}
	}
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(data), int64(len(data)), opts)
	return err
}

func (s objectStore) policy(ctx context.Context, key string) (*api.Meta, error) {
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return nil, err
	}
	raw := info.Metadata.Get("X-Amz-Meta-Bard-Policy")
	if raw == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	var p readPolicy
	if err != nil || json.Unmarshal(data, &p) != nil || p.ExpiresAt <= 0 || !api.Version.MatchString(p.Version) {
		return nil, nil
	}
	return &api.Meta{ExpiresAt: p.ExpiresAt, Version: p.Version, Readers: p.Readers}, nil
}

func storageError(err error, message string) error {
	status := minio.ToErrorResponse(err).StatusCode
	switch {
	case errors.Is(err, oversized):
		return failure(422, "oversized archive object")
	case errors.Is(err, missing) || status == 404:
		return failure(404, "snapshot unavailable")
	case status == 401 || status == 403:
		return failure(403, "storage access denied")
	case status >= 400 && status < 500:
		return failure(status, message)
	default:
		return failure(502, message)
	}
}

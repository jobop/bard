package archive

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Both the HTTP service and native S3 clients use the same object envelope.
// An object replacement updates the policy and the body atomically.
func (s Service) Save(ctx context.Context, node, id string, m api.Meta, data []byte) error {
	if !api.Name.MatchString(s.Namespace) || !api.ValidID(id) || !strings.HasPrefix(id, node+"/") {
		return failure(403, "access denied")
	}
	if !m.Valid() || m.Size == 0 || m.Format == "" || len(data) != m.Size || api.Digest(data) != m.Version {
		return failure(400, "invalid snapshot")
	}
	now := time.Now().Unix()
	if m.ExpiresAt == 0 {
		m.ExpiresAt = now + api.DefaultRetention
	}
	if m.Expired(now) || m.ExpiresAt > now+31536000 {
		return failure(410, "invalid or expired session")
	}
	body, err := json.Marshal(stored{Publication: api.Publication{Session: id, Meta: m}, Data: data})
	if err != nil || len(body) > maxBody {
		return failure(413, "snapshot too large")
	}
	key := s.objectKey(s.Namespace, id)
	switch store := s.Store.(type) {
	case *memory:
		err = store.put(key, body, m.ExpiresAt)
	case objectStore:
		err = store.putSnapshot(ctx, key, body, m)
	default:
		err = s.Store.Put(ctx, key, body)
	}
	if errors.Is(err, quotaExceeded) {
		return failure(http.StatusInsufficientStorage, err.Error())
	}
	if err != nil {
		return storageError(err, "storage write failed")
	}
	return nil
}

func failure(status int, message string) error {
	return &api.HTTPError{Status: status, Message: message}
}

func (s Service) authorize(node, id string, m api.Meta) error {
	if m.Expired(time.Now().Unix()) {
		return failure(410, "snapshot expired")
	}
	if !s.Auth.None() && !strings.HasPrefix(id, node+"/") && !slices.Contains(m.Readers, node) {
		return failure(403, "access denied")
	}
	return nil
}

func (s Service) load(ctx context.Context, node, id string) (stored, error) {
	b, err := s.Store.Get(ctx, s.objectKey(s.Namespace, id))
	if err != nil {
		return stored{}, storageError(err, "storage read failed")
	}
	var doc stored
	if json.Unmarshal(b, &doc) != nil || doc.Session != id || !doc.Meta.Valid() {
		return stored{}, failure(422, "invalid archive object")
	}
	if err = s.authorize(node, id, doc.Meta); err != nil {
		return stored{}, err
	}
	if doc.Meta.Format == "" {
		doc.Data = doc.Records
	}
	if len(doc.Data) > api.MaxFile || doc.Meta.Size > 0 && len(doc.Data) != doc.Meta.Size || api.Digest(doc.Data) != doc.Meta.Version {
		return stored{}, failure(422, "corrupt snapshot")
	}
	return doc, nil
}

// Read returns nil bytes only when a verified local copy can be reused.
// Finalization always requests a full read-back, even after a successful PUT.
func (s Service) Read(ctx context.Context, node, id, version string, cached bool) ([]byte, error) {
	if !api.Name.MatchString(s.Namespace) || !api.ValidID(id) || !api.Name.MatchString(node) || !api.Version.MatchString(version) {
		return nil, failure(400, "invalid snapshot request")
	}
	if store, ok := s.Store.(objectStore); ok && cached {
		m, err := store.policy(ctx, s.objectKey(s.Namespace, id))
		if err != nil {
			return nil, storageError(err, "storage lookup failed")
		}
		if m != nil {
			if err = s.authorize(node, id, *m); err != nil {
				return nil, err
			}
			if m.Version != version {
				return nil, failure(409, "stale version")
			}
			return nil, nil
		}
	}
	doc, err := s.load(ctx, node, id)
	if err != nil {
		return nil, err
	}
	if doc.Meta.Version != version {
		return nil, failure(409, "stale version")
	}
	if cached {
		return nil, nil
	}
	return doc.Data, nil
}

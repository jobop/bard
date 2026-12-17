package archive

import (
	"bytes"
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
func (s Service) Save(ctx context.Context, node, id string, m api.Meta, data []byte) (api.StoreReceipt, error) {
	var empty api.StoreReceipt
	if !api.Name.MatchString(s.Namespace) || !api.ValidID(id) || !strings.HasPrefix(id, node+"/") {
		return empty, failure(403, "access denied")
	}
	if !m.Valid() || m.Size == 0 || m.Format == "" || len(data) != m.Size || api.Digest(data) != m.Version {
		return empty, failure(400, "invalid snapshot")
	}
	now := time.Now().Unix()
	if m.Format == "session-json" && m.Revision <= 0 {
		return empty, failure(400, "SDK snapshots require a positive revision")
	}
	if m.StartedAt == 0 {
		m.StartedAt = now
	}
	if m.ExpiresAt == 0 {
		m.ExpiresAt = now + api.DefaultRetention
	}
	if m.StartedAt < 0 || m.StartedAt >= m.ExpiresAt || m.Expired(now) || m.ExpiresAt > now+31536000 {
		return empty, failure(410, "invalid or expired session")
	}
	doc := stored{Publication: api.Publication{Session: id, Meta: m}, Data: data}
	err := s.putDocument(ctx, node, s.objectKey(s.Namespace, id), doc)
	if errors.Is(err, errIndexOffline) {
		return empty, errIndexOffline
	}
	if errors.Is(err, ErrConflict) {
		// Only the owner can reach this path. A replay must preserve the
		// stored bytes, readers and metadata, including the original deadline.
		if m.Format == "session-json" || m.StoreBase != nil {
			doc, readErr := s.load(ctx, node, id)
			if readErr != nil {
				var e *api.HTTPError
				if errors.As(readErr, &e) && (e.Status == 404 || e.Status == 410) {
					return empty, failure(409, "base snapshot unavailable")
				}
				return empty, readErr
			}
			if doc.Meta.Revision == m.Revision && doc.Meta.Version == m.Version {
				old := doc.Meta
				old.StartedAt, old.ExpiresAt = m.StartedAt, m.ExpiresAt
				if sameMetadata(old, m) {
					return doc.Meta.StoreReceipt(), nil
				}
			}
		}
		return empty, failure(409, err.Error())
	}
	if errors.Is(err, quotaExceeded) {
		return empty, failure(http.StatusInsufficientStorage, err.Error())
	}
	if err != nil {
		return empty, storageError(err, "storage write failed")
	}
	return m.StoreReceipt(), nil
}

// Compare the wire representation so omitted empty lists and maps compare equal.
func sameMetadata(a, b api.Meta) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	return err == nil && bytes.Equal(left, right)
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
	return s.loadVersion(ctx, node, id, "")
}

func (s Service) checkDocument(node, id string, doc stored) (stored, error) {
	if doc.Session != id || !doc.Meta.Valid() {
		return stored{}, failure(422, "invalid archive object")
	}
	if err := s.authorize(node, id, doc.Meta); err != nil {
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

// EventPrefix is restricted to the owner and uses the same authorization and
// integrity checks as downloads. Consumers cannot request it through the SDK.
func (s Service) EventPrefix(ctx context.Context, node, id string) ([]byte, int64, error) {
	if !api.ValidID(id) || !strings.HasPrefix(id, node+"/") {
		return nil, 0, failure(403, "access denied")
	}
	doc, err := s.load(ctx, node, id)
	if err != nil {
		return nil, 0, err
	}
	if doc.Meta.Format != "session-json" || doc.Meta.Revision < 1 {
		return nil, 0, failure(409, "invalid event prefix")
	}
	return doc.Data, doc.Meta.Revision, nil
}

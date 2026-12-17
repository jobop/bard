package archive

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
)

type versionStore interface {
	putVersion(context.Context, string, stored) error
	getVersion(context.Context, string, string) (stored, api.Meta, error)
}

func (s Service) saveHTTP(r *http.Request, node, id string, m api.Meta, data []byte) (api.StoreReceipt, error) {
	base, err := requestBase(r)
	if err != nil {
		return api.StoreReceipt{}, err
	}
	m.StoreBase = &base
	return s.Save(r.Context(), node, id, m, data)
}
func requestBase(r *http.Request) (api.StoreBase, error) {
	// No precondition is create-only. Never let an older client bypass CAS.
	base := api.StoreBase{Version: r.Header.Get("Bard-Base-Version")}
	rev := r.Header.Get("Bard-Base-Revision")
	if len(r.Header.Values("Bard-Base-Revision")) > 1 || len(r.Header.Values("Bard-Base-Version")) > 1 {
		return api.StoreBase{}, failure(400, "duplicate base precondition")
	}
	if base.Version != "" || rev != "" {
		n, err := strconv.ParseInt(rev, 10, 64)
		if err != nil || n < 0 || !api.Version.MatchString(base.Version) {
			return api.StoreBase{}, failure(400, "invalid base revision or version")
		}
		base.Revision = n
	}
	return base, nil
}

func (s Service) putDocument(ctx context.Context, node, key string, doc stored) error {
	if backend, ok := s.Store.(versionStore); ok {
		return backend.putVersion(ctx, key, doc)
	}
	// External two-method backends can only replace one opaque envelope.
	if _, s3 := s.Store.(objectStore); !s3 && doc.Meta.StoreBase != nil {
		old, err := s.load(ctx, node, doc.Session)
		if err == nil {
			if doc.Meta.StoreConflict(old.Meta) {
				return ErrConflict
			}
			if old.Meta.Version != doc.Meta.Version {
				old.Previous = nil
				doc.Previous = &old
			}
		} else {
			var e *api.HTTPError
			if !errors.As(err, &e) || (e.Status != 404 && e.Status != 410) {
				return err
			}
		}
	}
	body, err := json.Marshal(doc)
	if err != nil || len(body) > 2*maxBody || doc.Previous == nil && len(body) > maxBody {
		return failure(413, "snapshot too large")
	}
	return s.Store.Put(ctx, key, body, doc.Meta)
}

func (s Service) loadVersion(ctx context.Context, node, id, version string) (stored, error) {
	key := s.objectKey(s.Namespace, id)
	if backend, ok := s.Store.(versionStore); ok {
		doc, head, err := backend.getVersion(ctx, key, version)
		if errors.Is(err, errIndexOffline) {
			return stored{}, errIndexOffline
		}
		if err != nil {
			return stored{}, storageError(err, "storage read failed")
		}
		if head.Version != "" {
			if !head.Valid() {
				return stored{}, failure(422, "invalid policy")
			}
			if err := s.authorize(node, id, head); err != nil {
				return stored{}, err
			}
		}
		if version != "" && doc.Meta.Version != version {
			return stored{}, failure(409, "stale version")
		}
		return s.checkDocument(node, id, doc)
	}
	if backend, ok := s.Store.(objectStore); ok && version != "" {
		info, err := backend.client.StatObject(ctx, backend.bucket, key, minio.StatObjectOptions{})
		if err != nil {
			return stored{}, storageError(err, "storage lookup failed")
		}
		if info.Metadata.Get("X-Amz-Meta-Bard-Previous") == version {
			head := objectPolicy(info)
			if head == nil {
				current, e := s.load(ctx, node, id)
				if e != nil {
					return stored{}, e
				}
				if current.Meta.Version != info.Metadata.Get("X-Amz-Meta-Bard-Version") {
					return stored{}, failure(409, "stale version")
				}
				head = &current.Meta
			}
			if err := s.authorize(node, id, *head); err != nil {
				return stored{}, err
			}
			key += ".previous"
		}
	}
	b, err := s.Store.Get(ctx, key)
	if err != nil {
		return stored{}, storageError(err, "storage read failed")
	}
	var doc stored
	if json.Unmarshal(b, &doc) != nil {
		return stored{}, failure(422, "invalid archive object")
	}
	doc, err = s.checkDocument(node, id, doc)
	if err != nil || version == "" || doc.Meta.Version == version {
		return doc, err
	}
	if doc.Previous == nil || doc.Previous.Meta.Version != version {
		return stored{}, failure(409, "stale version")
	}
	return s.checkDocument(node, id, *doc.Previous)
}

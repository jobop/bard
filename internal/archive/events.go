package archive

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Queue the original event (including its CAS base), not a reconstructed
// snapshot whose prefix may belong to a different concurrent writer.
type storeWrite struct {
	ID    string
	Meta  api.Meta
	Base  api.StoreBase
	Limit int
}

type writeReceipt struct {
	api.StoreReceipt
	Size int `json:"size,omitempty"`
}

func (s Service) writeHTTP(w http.ResponseWriter, r *http.Request, node, id string, m api.Meta, data []byte) {
	base, err := requestBase(r)
	if err != nil {
		writeFailure(w, err)
		return
	}
	item := storeWrite{ID: id, Meta: m, Base: base}
	if r.Method == http.MethodPost {
		limit, err := strconv.Atoi(r.Header.Get("Bard-Max-Bytes"))
		if err != nil || limit < 1 || limit > api.MaxFile || m.Format != "session-json" || m.Size != len(data) || m.Version != api.Digest(data) || m.Revision < 1 || m.Revision > int64(limit) || len(data) > limit || !json.Valid(data) {
			http.Error(w, "invalid SDK event", 400)
			return
		}
		item.Limit = limit
	}
	receipt, err := s.applyWrite(r.Context(), node, item, data)
	if errors.Is(err, errIndexOffline) && r.Context().Err() == nil {
		if store, ok := s.Store.(*indexedStore); ok {
			now := time.Now().Unix()
			if m.StartedAt == 0 {
				item.Meta.StartedAt = now
			}
			if m.ExpiresAt == 0 {
				item.Meta.ExpiresAt = now + api.DefaultRetention
			}
			if item.Meta.StartedAt < 0 || item.Meta.StartedAt >= item.Meta.ExpiresAt || item.Meta.Expired(now) || item.Meta.ExpiresAt > now+31536000 {
				http.Error(w, "invalid snapshot lifetime", 410)
				return
			}
			store.accept(w, r, s.objectKey(s.Namespace, id), item, data)
			return
		}
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	api.Reply(w, receipt)
}

func (s Service) applyWrite(ctx context.Context, node string, item storeWrite, data []byte) (writeReceipt, error) {
	var receipt writeReceipt
	m := item.Meta
	if item.Limit > 0 {
		var prefix []byte
		var revision int64
		var err error
		if m.Revision > 1 {
			prefix, revision, err = s.EventPrefix(ctx, node, item.ID)
			if err != nil {
				return receipt, err
			}
		}
		data, err = api.AppendEvent(m, data, prefix, revision)
		if err != nil {
			return receipt, failure(409, err.Error())
		}
		if len(data) > item.Limit {
			return receipt, failure(413, "event log exceeds upload limit")
		}
		m.Version, m.Count, m.Size = api.Digest(data), int(m.Revision), len(data)
		receipt.Size = m.Size
	}
	m.StoreBase = &item.Base
	var err error
	receipt.StoreReceipt, err = s.Save(ctx, node, item.ID, m, data)
	return receipt, err
}

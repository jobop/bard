package archive

import (
	"encoding/json"
	"errors"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"io"
	"net/http"
	"slices"
	"strings"
)

type Service struct {
	Auth  api.Auth
	Topic string
	Store Store
}

// Body and ACL are replaced together, including when only readers change.
type stored struct {
	api.Publication
	Data    []byte          `json:"data,omitempty"`
	Records json.RawMessage `json:"records,omitempty"` // Legacy v1 text snapshots.
}

func (s Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, t := identity.PeerFor(s.Auth, r)
	if n == "" || t != s.Topic {
		http.Error(w, "access denied", 403)
		return
	}
	id, ok := strings.CutPrefix(r.URL.Path, api.Files)
	if !ok || !api.ValidID(id) {
		http.NotFound(w, r)
		return
	}
	owner := strings.HasPrefix(id, n+"/")
	switch r.Method {
	case "PUT":
		if !owner {
			http.Error(w, "access denied", 403)
			return
		}
		var m api.Meta
		if json.Unmarshal([]byte(r.Header.Get("Bard-Meta")), &m) != nil || !m.Valid() || m.Size == 0 || m.Format == "" {
			http.Error(w, "invalid metadata", 400)
			return
		}
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(m.Size)))
		if e != nil || len(b) != m.Size || api.Digest(b) != m.Version {
			http.Error(w, "invalid snapshot", 400)
			return
		}
		data, _ := json.Marshal(stored{Publication: api.Publication{Session: id, Meta: m}, Data: b})
		if len(data) > maxBody {
			http.Error(w, "snapshot too large", 413)
			return
		}
		if err := s.Store.Put(r.Context(), s.objectKey(t, id), data); err != nil {
			http.Error(w, "storage write failed", 502)
			return
		}
		api.Reply(w, m.Version)
	case "GET":
		b, e := s.Store.Get(r.Context(), s.objectKey(t, id))
		if errors.Is(e, missing) {
			http.Error(w, "snapshot unavailable", 404)
			return
		}
		var doc stored
		if e != nil || json.Unmarshal(b, &doc) != nil || doc.Session != id || !doc.Meta.Valid() {
			http.Error(w, "storage read failed", 502)
			return
		}
		if !s.Auth.None() && !owner && !slices.Contains(doc.Meta.Readers, n) {
			http.Error(w, "access denied", 403)
			return
		}
		if doc.Meta.Format == "" {
			doc.Data = doc.Records
		}
		if len(doc.Data) > api.MaxFile || api.Digest(doc.Data) != doc.Meta.Version {
			http.Error(w, "corrupt snapshot", 502)
			return
		}
		api.SendFile(w, r, doc.Meta, doc.Data)
	default:
		http.Error(w, "unsupported method", 405)
	}
}
func (s Service) objectKey(topic, id string) string {
	if s.Auth.None() {
		return "bard/none/v1/" + topic + "/" + id + ".json"
	}
	return key(topic, id)
}
func key(topic, sid string) string { return "bard/v1/" + topic + "/" + sid + ".json" }

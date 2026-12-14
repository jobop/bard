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
	Topic string
	Store Store
}

func (s Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, t := identity.Peer(r)
	if n == "" || t != s.Topic {
		http.Error(w, "access denied", 403)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/snapshots":
		var doc api.Snapshot
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		dec.DisallowUnknownFields()
		if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || !doc.Valid() {
			http.Error(w, "invalid snapshot", 400)
			return
		}
		if !strings.HasPrefix(doc.Session, n+"/") {
			http.Error(w, "access denied", 403)
			return
		}
		data, _ := json.Marshal(doc)
		if len(data) > maxBody {
			http.Error(w, "snapshot too large", 413)
			return
		}
		if err := s.Store.Put(r.Context(), key(t, doc.Session), data); err != nil {
			http.Error(w, "storage write failed", 502)
			return
		}
		api.Reply(w, doc.Meta.Version)
	case r.Method == "POST" && r.URL.Path == "/v1/read":
		var q api.Query
		if !api.Decode(w, r, &q) {
			return
		}
		if !api.ValidID(q.Session) {
			http.Error(w, "invalid session", 400)
			return
		}
		b, e := s.Store.Get(r.Context(), key(t, q.Session))
		if errors.Is(e, missing) {
			http.Error(w, "snapshot unavailable", 404)
			return
		}
		var doc api.Snapshot
		if e != nil || json.Unmarshal(b, &doc) != nil || doc.Session != q.Session || !doc.Valid() {
			http.Error(w, "storage read failed", 502)
			return
		}
		if !strings.HasPrefix(q.Session, n+"/") && !slices.Contains(doc.Meta.Readers, n) {
			http.Error(w, "access denied", 403)
			return
		}
		if q.Version != doc.Meta.Version {
			http.Error(w, "stale version", 409)
			return
		}
		page, e := api.Slice(q, doc.Records)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		api.Reply(w, page)
	default:
		http.NotFound(w, r)
	}
}
func key(topic, sid string) string { return "bard/v1/" + topic + "/" + sid + ".json" }

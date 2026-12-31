package archive

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
)

// NewServer serves the same wire protocol for built-in and application backends.
func NewServer(c api.Config, backend Store) (*http.Server, error) {
	if backend == nil {
		return nil, fmt.Errorf("missing Session Store backend")
	}
	if c.Namespace == "" {
		c.Namespace = api.DefaultNamespace
	}
	if !api.Name.MatchString(c.Namespace) {
		return nil, fmt.Errorf("invalid Store namespace")
	}
	verify, err := identity.StoreServer(c)
	if err != nil {
		return nil, err
	}
	srv := api.HTTP(Service{Verify: verify, Auth: c.Auth, Namespace: c.Namespace, Store: backend})
	srv.Addr = c.Listen

	srv.ReadTimeout = 95 * time.Second
	srv.WriteTimeout = 110 * time.Second
	return srv, nil
}

type Service struct {
	Verify    identity.StoreVerifier
	Auth      api.Auth
	Namespace string
	Store     Store
}

// Body and ACL are replaced together, including when only readers change.
type stored struct {
	Previous *stored `json:"previous,omitempty"`
	api.Publication
	Data    []byte          `json:"data,omitempty"`
	Records json.RawMessage `json:"records,omitempty"` // Legacy v1 text snapshots.
}

func (s Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var n, t string
	if s.Auth.None() {
		n, t = identity.Peer(r)
	} else {
		if s.Verify != nil {
			n = s.Verify(r)
		}
		if n == "" {
			switch s.Auth.Mode {
			case "basic":
				w.Header().Set("WWW-Authenticate", `Basic realm="Bard Store"`)
			case "bearer":
				w.Header().Set("WWW-Authenticate", `Bearer realm="Bard Store"`)
			}
			http.Error(w, "invalid Store credentials", http.StatusUnauthorized)
			return
		}
		t = s.Namespace
	}
	if n == "" || t != s.Namespace {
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
	case "PUT", "POST":
		if !owner {
			http.Error(w, "access denied", 403)
			return
		}
		var m api.Meta
		err := json.Unmarshal([]byte(r.Header.Get("Bard-Meta")), &m)
		if size := max(int64(m.Size), r.ContentLength); size > api.MaxFile {
			w.Header().Set("Bard-Max-Bytes", strconv.Itoa(api.MaxFile))
			http.Error(w, fmt.Sprintf("snapshot declares %d bytes, exceeding the Store limit of %d bytes", size, api.MaxFile), 413)
			return
		}
		if err != nil || !m.Valid() || m.Size == 0 || m.Format == "" {
			http.Error(w, "invalid metadata", 400)
			return
		}
		// Avoid repeatedly growing and copying a known-size HTTP body.
		// Bound preallocation when the declared length is untrusted.
		var b []byte
		var e error
		if r.ContentLength == int64(m.Size) && m.Size <= 1<<20 {
			b = make([]byte, m.Size)
			_, e = io.ReadFull(r.Body, b)
		} else {
			b, e = io.ReadAll(http.MaxBytesReader(w, r.Body, int64(m.Size)))
		}
		if e != nil {
			http.Error(w, "invalid snapshot", 400)
			return
		}
		s.writeHTTP(w, r, n, id, m, b)
	case "GET":
		if r.URL.Query().Has("receipt") {
			backend, ok := s.Store.(*indexedStore)
			if !ok || !owner {
				http.Error(w, "access denied", 403)
				return
			}
			backend.status(w, r, s.objectKey(s.Namespace, id))
			return
		}
		version := r.URL.Query().Get("version")
		doc, err := s.loadVersion(r.Context(), n, id, version)
		if err == errIndexOffline && r.Context().Err() == nil {
			if cached, ok := s.offlineBody(n, id, version); ok {
				doc, err = cached, nil
				w.Header().Set("Bard-Degraded", "index-offline")
			}
		}
		if err != nil {
			writeFailure(w, err)
			return
		}
		if owner && doc.Meta.Format == "session-json" {
			w.Header().Set("Bard-Event-Revision", strconv.FormatInt(doc.Meta.Revision, 10))
		}
		api.SendFile(w, r, doc.Meta, doc.Data)
	default:
		http.Error(w, "unsupported method", 405)
	}
}
func (s Service) objectKey(namespace, id string) string {
	if s.Auth.None() {
		return "bard/none/v1/" + namespace + "/" + id + ".json"
	}
	return key(namespace, id)
}
func key(namespace, sid string) string { return "bard/v1/" + namespace + "/" + sid + ".json" }

func writeFailure(w http.ResponseWriter, err error) {
	if e, ok := err.(*api.HTTPError); ok {
		http.Error(w, e.Message, e.Status)
		return
	}
	http.Error(w, "archive unavailable", 502)
}

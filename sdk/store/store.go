// Package store embeds Bard's Session Store protocol in a separate HTTP service.
// Agent integrations use their local daemon and never receive a storage handle.
package store

import (
	"net/http"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
)

// Meta carries the revision, SHA-256 version and expiry of the JSON envelope.
type Meta = api.Meta

// SessionStore persists opaque envelopes. Put must atomically reject stale
// revisions using Meta.ConflictsWith against a non-expired row. Get returns
// ErrMissing for absent keys. Do not expose the backend directly to agents.
type SessionStore = archive.Store

var (
	ErrMissing  = archive.ErrMissing
	ErrConflict = archive.ErrConflict
)

// Handler requires a TLS listener that verifies client certificates. It owns
// request validation, reader authorization, envelopes and conditional reads.
func Handler(namespace string, backend SessionStore) http.Handler {
	return archive.Service{Namespace: namespace, Store: backend}
}

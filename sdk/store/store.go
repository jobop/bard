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

// SessionStore persists opaque envelopes. Put must atomically return ErrConflict
// without replacing a live row if incoming.StoreConflict(current) is true.
// Handler verifies SDK replays and returns the original receipt. Get returns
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

// ReadRequest is derived from the verified peer and the stored metadata.
type ReadRequest = archive.ReadRequest
type Authorizer = archive.Authorizer

// AuthorizedHandler applies an additional application check after the reader ACL.
func AuthorizedHandler(namespace string, backend SessionStore, allow Authorizer) http.Handler {
	if allow == nil {
		panic("nil read authorizer")
	}
	return archive.Service{Namespace: namespace, Store: backend, Authorize: allow}
}

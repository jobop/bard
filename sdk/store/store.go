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
// if incoming.StoreConflict(current) is true. Compare against Meta{} for
// absent or expired rows. StoreBase is transient and must not be persisted.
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

// Config contains HTTP listener options only. Storage and credential material
// stay outside the public SDK. Environment references follow bard store.
type Config struct {
	Listen, Namespace, Cert, Key, CA string
	Auth                             Auth
}
type Auth = api.Auth
type Client = api.StorePrincipal
type Credential = api.StoreCredential

// NewServer exposes an application-supplied SessionStore with the same five
// authentication modes as bard store. When TLSConfig is nil, use ListenAndServe
// on a trusted network. Otherwise use ListenAndServeTLS("", "").
func NewServer(c Config, backend SessionStore) (*http.Server, error) {
	cfg := api.Config{Listen: c.Listen, Namespace: c.Namespace, Cert: c.Cert, Key: c.Key, CA: c.CA, Auth: c.Auth}
	cfg.DefaultAuth()
	if cfg.Listen == "" && cfg.Auth.None() {
		cfg.Listen = "127.0.0.1:8081"
	}
	return archive.NewServer(cfg, backend)
}

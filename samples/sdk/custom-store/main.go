// Example of a separate application using only Bard's public Go Store SDK.
// This volatile backend is for the integration fixture, not durable storage.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/jobop/bard/sdk/store"
)

type row struct {
	meta store.Meta
	body []byte
}
type backend struct {
	mu   sync.Mutex
	rows map[string]row
}

func (b *backend) Get(_ context.Context, key string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rows[key]
	if !ok || r.meta.Expired(time.Now().Unix()) {
		delete(b.rows, key)
		return nil, store.ErrMissing
	}
	return bytes.Clone(r.body), nil
}

func (b *backend) Put(_ context.Context, key string, body []byte, meta store.Meta) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.rows[key].meta
	if old.Expired(time.Now().Unix()) {
		old = store.Meta{}
	}
	if meta.StoreConflict(old) {
		return store.ErrConflict
	}
	if _, ok := b.rows[key]; !ok && len(b.rows) >= 32 {
		return errors.New("fixture capacity reached")
	}
	meta.StoreBase = nil
	b.rows[key] = row{meta, bytes.Clone(body)}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: custom-store CONFIG.json")
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	var c store.Config
	if err = json.Unmarshal(raw, &c); err != nil {
		log.Fatal(err)
	}
	srv, err := store.NewServer(c, &backend{rows: map[string]row{}})
	if err != nil {
		log.Fatal(err)
	}
	if c.Auth.Mode == "none" {
		log.Fatal(srv.ListenAndServe())
	}
	log.Fatal(srv.ListenAndServeTLS("", ""))
}

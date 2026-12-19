package archive

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jobop/bard/internal/api"
	"github.com/klauspost/compress/s2"
)

func TestNamespaceOfflineIndexBoundaries(t *testing.T) {
	backend := &indexedStore{}
	service := Service{Auth: api.Auth{Mode: "bearer"}, Store: backend, Namespace: "prod"}
	data := []byte("private")
	m := api.Meta{Provider: "pi", Count: 1, Format: "native-jsonl", Readers: []string{"reader"}, Size: len(data), Version: api.Digest(data), ExpiresAt: time.Now().Unix() + 3600}
	const id = "owner/app"
	doc := stored{Publication: api.Publication{Session: id, Meta: m}, Data: data}
	check := func(node, version string, want bool) {
		t.Helper()
		if _, ok := service.offlineBody(node, id, version); ok != want {
			t.Fatalf("node=%s namespace=%s version=%s got %v", node, service.Namespace, version, ok)
		}
	}
	key := service.objectKey("prod", id)
	backend.cache.remember(key, doc, m, time.Now().Add(-offlineWindow))
	check("owner", m.Version, false)
	backend.cache.remember(key, doc, m, time.Now())
	check("owner", m.Version, true)
	check("owner", "", false)
	check("reader", m.Version, false)
	check("owner", api.Digest(nil), false)
	service.Namespace = "dev"
	check("owner", m.Version, false)
	service.Namespace = "prod"
	service.Auth = api.Auth{}

	check("reader", m.Version, false)
	backend.cache.remember(service.objectKey("prod", id), doc, m, time.Now())
	check("reader", m.Version, true)
	expired := m
	expired.ExpiresAt = time.Now().Unix() - 1
	backend.cache.remember(service.objectKey("prod", id), doc, expired, time.Now())
	check("reader", m.Version, false)
}

func TestStoreQueueBoundAndRestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c := api.Config{MySQL: &api.MySQL{StateDir: dir, MaxPending: 1}}
	q, err := openQueue(c)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ctx := context.Background()
	item := storeWrite{ID: "owner/a", Meta: api.Meta{ExpiresAt: time.Now().Unix() + 60, Version: api.Digest([]byte("body"))}}
	id, err := q.enqueue(ctx, "k", item, []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	if again, err := q.enqueue(ctx, "k", item, []byte("body")); err != nil || again != id {
		t.Fatal("duplicate pending write", err)
	}
	var fail *api.HTTPError
	if _, err := q.enqueue(ctx, "k2", item, []byte("body")); !errors.As(err, &fail) || fail.Status != 507 {
		t.Fatal("expected backpressure", err)
	}
	q.Close()
	q, err = openQueue(c)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	store := indexedStore{queue: q}
	for key, want := range map[string]int{"k": 202, "other": 404} {
		w := httptest.NewRecorder()
		store.status(w, httptest.NewRequest("GET", "/?receipt="+id, nil), key)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestStoreIndexFailures(t *testing.T) {
	for code, want := range map[uint16]bool{1045: false, 1146: false, 1213: false, 1040: true, 2006: true} {
		if got := indexError(context.Background(), &mysql.MySQLError{Number: code}); errors.Is(got, errIndexOffline) != want {
			t.Fatal(code, got)
		}
	}
	encoded := s2.Encode(nil, []byte("session"))
	if _, err := decodePending(encoded, 8); err == nil {
		t.Fatal("size mismatch accepted")
	}
	if body, err := decodePending(encoded, 7); err != nil || string(body) != "session" {
		t.Fatal(body, err)
	}
}

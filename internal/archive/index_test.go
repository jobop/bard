package archive

import (
	"context"
	"database/sql"
	"encoding/json"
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

func TestCommittedRetryMatchesOriginalWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	q, err := openQueue(api.Config{MySQL: &api.MySQL{StateDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE bard_store_receipts(ticket TEXT, receipt BLOB)"); err != nil {
		t.Fatal(err)
	}
	idx := indexedStore{queue: q, db: db}
	ctx := context.Background()
	for _, method := range []string{"PUT", "POST"} {
		t.Run(method, func(t *testing.T) {
			mem, _ := Open(api.Storage{Type: "memory"})
			svc := Service{Namespace: "demo", Store: mem}
			key := svc.objectKey("demo", sharedID)
			body := []byte(`{"op":"work"}`)
			now := time.Now().Unix()
			item := storeWrite{ID: sharedID, Meta: api.Meta{Provider: "x-work", Harness: "x-work", Format: "session-json", Count: 1, Revision: 1, Size: len(body), Version: api.Digest(body), StartedAt: now, ExpiresAt: now + 60}}
			if method == "POST" {
				item.Limit = 8192
			}
			write := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				idx.accept(w, httptest.NewRequest(method, api.Files+sharedID, nil), key, item, body)
				return w
			}
			accepted := write()
			if accepted.Code != 202 {
				t.Fatal(accepted.Code, accepted.Body)
			}
			if err := idx.replayOne(ctx, svc); err != nil {
				t.Fatal(err)
			}
			doc, err := svc.load(ctx, "worker", sharedID)
			if err != nil {
				t.Fatal(err)
			}
			want := writeReceipt{StoreReceipt: doc.Meta.StoreReceipt()}
			if method == "POST" {
				want.Size = len(doc.Data)
			}
			poll := httptest.NewRecorder()
			idx.status(poll, httptest.NewRequest("GET", accepted.Header().Get("Location"), nil), key)
			var status struct {
				Status  string
				Receipt writeReceipt
			}
			if poll.Code != 200 || json.Unmarshal(poll.Body.Bytes(), &status) != nil || status.Status != "committed" || status.Receipt != want {
				t.Errorf("poll: %d %s, want %+v", poll.Code, poll.Body, want)
			}
			w := write()
			var got writeReceipt
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != want {
				t.Errorf("retry: %d %s, want %+v", w.Code, w.Body, want)
			}
		})
	}
}

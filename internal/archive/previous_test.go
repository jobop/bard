package archive

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

const sharedID = "worker/job"

func writeTestBody(s Service, body, base string, revision int64, readers []string) error {
	data := []byte(body)
	m := api.Meta{Format: "session-json", Harness: "x-work", Provider: "x-work", Size: len(data), Version: api.Digest(data), Count: 1, Revision: revision, Readers: readers}
	req := httptest.NewRequest("PUT", "/", nil)
	req.Header.Set("Bard-Base-Version", base)
	if base != "" {
		req.Header.Set("Bard-Base-Revision", fmt.Sprint(revision-1))
	}
	_, err := s.saveHTTP(req, "worker", sharedID, m, data)
	return err
}

func expectCode(t *testing.T, err error, status int) {
	t.Helper()
	if err == nil && status == 200 {
		return
	}
	var e *api.HTTPError
	if !errors.As(err, &e) || e.Status != status {
		t.Fatalf("expected %d, got %v", status, err)
	}
}

func TestPreviousConfirmedBody(t *testing.T) {
	configs := []api.Storage{{Type: "memory", MaxSessions: 1}, {Type: "file", Path: t.TempDir()}}
	if endpoint := os.Getenv("BARD_TEST_S3"); endpoint != "" {
		configs = append(configs, api.Storage{Type: "s3", Endpoint: endpoint, Insecure: true, Bucket: "bard-test", Region: "us-east-1"})
	}
	for _, cfg := range configs {
		t.Run(cfg.Type, func(t *testing.T) {
			backend, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if db, ok := backend.(*fileStore); ok {
				defer db.Close()
			}
			s := Service{Auth: api.Auth{Mode: "bearer"}, Namespace: "demo", Store: backend}
			ctx := context.Background()
			check := func(node, body string, want int) {
				t.Helper()
				doc, err := s.loadVersion(ctx, node, sharedID, api.Digest([]byte(body)))
				expectCode(t, err, want)
				if err == nil && string(doc.Data) != body {
					t.Fatal("wrong body")
				}
			}
			first := api.Digest([]byte("1"))
			second := api.Digest([]byte("2"))
			expectCode(t, writeTestBody(s, "1", "", 1, []string{"reader", "revoked"}), 200)
			for range 2 {
				expectCode(t, writeTestBody(s, "2", first, 2, []string{"reader", "new"}), 200)
				check("reader", "1", 200)
				check("new", "1", 403)
				check("revoked", "1", 403)
			}
			// A concurrent or delayed writer cannot evict either candidate.
			expectCode(t, writeTestBody(s, "3", first, 3, []string{"reader"}), 409)
			check("reader", "1", 200)
			check("reader", "2", 200)
			expectCode(t, writeTestBody(s, "3", second, 3, []string{"reader"}), 200)
			check("reader", "2", 200)
			check("reader", "1", 409)
			check("reader", "3", 200)
			// A prior ACL and deadline still govern the retained body.
			old, err := s.loadVersion(ctx, "worker", sharedID, second)
			if err != nil {
				t.Fatal(err)
			}
			old.Meta.ExpiresAt = time.Now().Unix() - 1
			_, err = s.checkDocument("reader", sharedID, old)
			expectCode(t, err, 410)
		})
	}
}

func TestConcurrentStoresBounded(t *testing.T) {
	cfg := api.Storage{Type: "file", Path: t.TempDir()}
	open := func() Service {
		backend, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { backend.(*fileStore).Close() })
		return Service{Auth: api.Auth{Mode: "bearer"}, Namespace: "test", Store: backend}
	}
	a, b, c := open(), open(), open()
	db := a.Store.(*fileStore)
	expectCode(t, writeTestBody(a, "initial", "", 1, nil), 200)
	base := api.Digest([]byte("initial"))
	for i := int64(2); i <= 32; i++ {
		type result struct {
			body string
			err  error
		}
		results := make(chan result, 3)
		for lane, s := range []Service{a, b, c} {
			go func() {
				body := fmt.Sprintf("%d-%d", i, lane)
				results <- result{body, writeTestBody(s, body, base, i, nil)}
			}()
		}
		var win result
		for range 3 {
			r := <-results
			if r.err != nil {
				expectCode(t, r.err, 409)
				continue
			}
			if win.body != "" {
				t.Fatal("multiple winners")
			}
			win = r
		}
		if win.body == "" {
			t.Fatal("no winner")
		}
		if _, err := b.loadVersion(context.Background(), "worker", sharedID, base); err != nil {
			t.Fatal(err)
		}
		base = api.Digest([]byte(win.body))
		var count int
		if err := db.QueryRow("SELECT count(*) FROM bodies").Scan(&count); err != nil || count != 2 {
			t.Fatal(count, err)
		}
	}
	// The hot read and overwrite paths do not parse the other version.
	if _, err := db.Exec("UPDATE bodies SET data=x'00' WHERE version<>?", base); err != nil {
		t.Fatal(err)
	}
	if _, err := open().loadVersion(context.Background(), "worker", sharedID, base); err != nil {
		t.Fatal(err)
	}
	expectCode(t, writeTestBody(b, "last", base, 33, nil), 200)
	// A failed insert rolls back pruning as well as the head update.
	if _, err := db.Exec("CREATE TRIGGER abort_insert BEFORE INSERT ON bodies BEGIN SELECT RAISE(ABORT,'disk error'); END"); err != nil {
		t.Fatal(err)
	}
	expectCode(t, writeTestBody(a, "aborted", api.Digest([]byte("last")), 34, nil), 502)
	for _, version := range []string{base, api.Digest([]byte("last"))} {
		if _, err := b.loadVersion(context.Background(), "worker", sharedID, version); err != nil {
			t.Fatal(err)
		}
	}
}

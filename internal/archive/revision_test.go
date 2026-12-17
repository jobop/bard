package archive

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestCompetingPublishers(t *testing.T) {
	for _, kind := range []string{"memory", "file"} {
		t.Run(kind, func(t *testing.T) {
			backend, err := Open(api.Storage{Type: kind, Path: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if db, ok := backend.(*fileStore); ok {
				defer db.Close()
			}
			service := Service{Store: backend, Namespace: "team"}
			const id = "app/work"
			ctx := context.Background()
			send := func(revision int64, body string) error {
				m := api.Meta{Provider: "x-worker", Harness: "x-worker", Count: 1, Revision: revision, Size: len(body), Version: api.Digest([]byte(body)), Format: "session-json", ExpiresAt: time.Now().Unix() + 60}
				return service.Save(ctx, "app", id, m, []byte(body))
			}
			// Writers can be on different hosts with no common daemon mutex.
			results := make(chan error, 16)
			for i := 1; i <= 16; i++ {
				go func(i int) { results <- send(int64(i), fmt.Sprint(i)) }(i)
			}
			conflict := func(err error) bool {
				var e *api.HTTPError
				return errors.As(err, &e) && e.Status == 409
			}
			for range 16 {
				if e := <-results; e != nil && !conflict(e) {
					t.Fatal(e)
				}
			}
			if !conflict(send(15, "15")) || !conflict(send(16, "0")) {
				t.Fatal("stale or ambiguous replacement")
			}
			if err := send(16, "16"); err != nil {
				t.Fatal(err)
			}
			b, err := service.Read(ctx, "app", id, api.Digest([]byte("16")), false)
			if err != nil || string(b) != "16" {
				t.Fatal(string(b), err)
			}
		})
	}
}

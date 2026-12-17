package archive

import (
	"context"
	"errors"
	"fmt"
	"os"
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
			service := Service{Auth: api.Auth{Mode: "bearer"}, Store: backend, Namespace: "team"}
			const id = "app/work"
			ctx := context.Background()
			send := func(revision int64, body string) error {
				m := api.Meta{Provider: "x-worker", Harness: "x-worker", Count: 1, Revision: revision, Size: len(body), Version: api.Digest([]byte(body)), Format: "session-json", ExpiresAt: time.Now().Unix() + 60}
				_, err := service.Save(ctx, "app", id, m, []byte(body))
				return err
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

func TestSDKReplay(t *testing.T) {
	stores := []api.Storage{{Type: "memory"}, {Type: "file", Path: t.TempDir()}}
	if endpoint := os.Getenv("BARD_TEST_S3"); endpoint != "" {
		stores = append(stores, api.Storage{Type: "s3", Endpoint: endpoint, Insecure: true, Bucket: "bard-test", Region: "us-east-1"})
	}
	for _, cfg := range stores {
		t.Run(cfg.Type, func(t *testing.T) {
			backend, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if db, ok := backend.(*fileStore); ok {
				defer db.Close()
			}
			service := Service{Auth: api.Auth{Mode: "bearer"}, Store: backend, Namespace: "test"}
			ctx := context.Background()
			const id = "app/replay"
			now := time.Now().Unix()
			body := []byte("42")
			m := api.Meta{Provider: "x-worker", Harness: "x-worker", Revision: 1, Format: "session-json", Readers: []string{"review"}, Count: 1, Version: api.Digest(body), Size: len(body), StartedAt: now - 30, ExpiresAt: now + 60}
			first, err := service.Save(ctx, "app", id, m, body)
			if err != nil || first != m.StoreReceipt() {
				t.Fatal(first, err)
			}
			replay := m
			replay.StartedAt += 30
			replay.ExpiresAt += 30
			// Replicas retry the same commit with different local timestamps.
			results := make(chan error, 6)
			for range cap(results) {
				go func() {
					receipt, err := service.Save(ctx, "app", id, replay, body)
					if err == nil && receipt != first {
						err = fmt.Errorf("deadline changed: %+v", receipt)
					}
					results <- err
				}()
			}
			for range cap(results) {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			for _, field := range []string{"readers", "description", "body"} {
				change := replay
				data := body
				switch field {
				case "readers":
					change.Readers = []string{"outsider"}
				case "description":
					change.Description = "modified"
				case "body":
					data = []byte("43")
					change.Version = api.Digest(data)
				}
				_, err := service.Save(ctx, "app", id, change, data)
				var conflict *api.HTTPError
				if !errors.As(err, &conflict) || conflict.Status != 409 {
					t.Fatalf("changed %s accepted: %v", field, err)
				}
			}
			if _, err := service.Read(ctx, "outsider", id, m.Version, false); err == nil {
				t.Fatal("reader grant changed")
			}
			doc, err := service.load(ctx, "review", id)
			if err != nil || doc.Meta.StoreReceipt() != first {
				t.Fatal("stored lifetime changed", doc.Meta, err)
			}
			replay.Revision++
			newer, err := service.Save(ctx, "app", id, replay, body)
			if err != nil || newer != replay.StoreReceipt() {
				t.Fatal(newer, err)
			}
		})
	}
}

package daemon

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/server"
)

func TestAppendStore(t *testing.T) {
	stores := []api.Storage{{Type: "embedded", Path: t.TempDir()}}
	if endpoint := os.Getenv("BARD_TEST_S3"); endpoint != "" {
		stores = append(stores, api.Storage{Type: "s3", Endpoint: endpoint, Insecure: true, Bucket: "bard-test", Region: "us-east-1"})
	}
	for _, storage := range stores {
		t.Run(storage.Type, func(t *testing.T) {
			auth := api.Auth{Mode: "none"}
			registry, err := server.New(api.Config{Auth: auth, Archives: map[string]string{"test": storage.Type}, Catalog: t.TempDir() + "/catalog"})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(registry)
			defer srv.Close()
			d, err := New(api.Config{Node: "app", Namespace: "test", Auth: auth, Server: strings.TrimPrefix(srv.URL, "http://"), Storage: storage}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			d.syncGraph()
			ctx := context.Background()
			const id = "app/log"
			send := func(seq int64, value string, ok bool) api.Publication {
				t.Helper()
				result, err := d.appendEvent(ctx, Session{ID: id, Meta: api.Meta{Harness: "x-orders", Format: "session-json", Revision: seq}, Data: []byte(value)})
				if (err == nil) != ok {
					t.Fatalf("sequence %d, expected success=%t, err=%v", seq, ok, err)
				}
				return result
			}
			send(0, "0", false)
			send(2, "2", false)
			send(1, "1", true)
			send(3, "3", false)
			second := send(2, "2", true)
			send(2, "9", false)
			send(1, "1", false)
			replay := send(2, "2", true)
			if second.Meta.Version != replay.Meta.Version || second.Meta.ExpiresAt != replay.Meta.ExpiresAt {
				t.Fatal("retry changed snapshot or expiry")
			}
			send(3, "3", true)
			data, rev, err := d.eventPrefix(ctx, id, 1024)
			var log eventLog
			if err != nil || rev != 3 || json.Unmarshal(data, &log) != nil || len(log.Events) != 3 {
				t.Fatalf("invalid prefix %s %v", data, err)
			}
			b, _ := json.Marshal(log.Events)
			if string(b) != "[1,2,3]" {
				t.Fatalf("events %s", b)
			}
		})
	}
}

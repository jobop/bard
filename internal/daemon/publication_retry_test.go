package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
	"github.com/jobop/bard/internal/server"
)

// Fail after the Store has accepted the bytes but before any directory row
// exists. A different process must be able to retry without a fresh TTL.
func TestRetryAfterLostRegistration(t *testing.T) {
	auth := api.Auth{Mode: "none"}
	store, err := archive.Open(api.Storage{Type: "memory"})
	if err != nil {
		t.Fatal(err)
	}
	files := httptest.NewServer(archive.Service{Auth: auth, Namespace: "team", Store: store})
	defer files.Close()
	address := strings.TrimPrefix(files.URL, "http://")
	reg, err := server.New(api.Config{Auth: auth, Archives: map[string]string{"team": address}, CallTTLSeconds: 10, SessionTTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	var attempts atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/publish" && attempts.Add(1) == 1 {
			http.Error(w, "directory unavailable", 503)
			return
		}
		reg.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	replica := func() *Daemon {
		d, err := New(api.Config{Auth: auth, Namespace: "team", Node: "app", Server: strings.TrimPrefix(proxy.URL, "http://"), Storage: api.Storage{Type: "http", Endpoint: address}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d.syncGraph()
		return d
	}
	ctx := context.Background()
	input := Session{ID: "app/order", Meta: api.Meta{Revision: 1, Format: "session-json", Harness: "x-orders"}, Data: []byte("42")}
	first := replica()
	original, err := first.Publish(ctx, input)
	first.Close()
	if err == nil || original.Meta.StartedAt == 0 || !strings.Contains(err.Error(), "registration failed") {
		t.Fatalf("expected failed registration, got %v", err)
	}
	time.Sleep(time.Until(time.Unix(original.Meta.StartedAt+1, 0)))
	next := replica()
	defer next.Close()
	retry, err := next.Publish(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	g, err := next.lookupRemote(input.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []api.Meta{retry.Meta, g.Sessions[input.ID]} {
		if m.StartedAt != original.Meta.StartedAt || m.ExpiresAt != original.Meta.ExpiresAt || m.Version != original.Meta.Version {
			t.Fatalf("retry changed original lifetime: before=%+v after=%+v", original.Meta, m)
		}
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected two publication attempts, got %d", attempts.Load())
	}
}

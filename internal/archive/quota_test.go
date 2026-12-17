package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestArchiveCapacity(t *testing.T) {
	ctx := context.Background()
	for _, cfg := range []api.Storage{{Type: "memory", MaxBytes: 32}, {Type: "memory", MaxSessions: 8}} {
		store, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var ok atomic.Int32
		var wg sync.WaitGroup
		for i := range 512 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := store.Put(ctx, fmt.Sprint(i), []byte("abcd"), api.Meta{})
				if err == nil {
					ok.Add(1)
				} else if err != quotaExceeded {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if ok.Load() != 8 {
			t.Fatal("quota race", ok.Load())
		}
	}
	store, _ := Open(api.Storage{Type: "memory", MaxBytes: 5, MaxSessions: 1})
	for i := 0; i < 1000; i++ {
		if err := store.Put(ctx, "same", []byte("12345"), api.Meta{}); err != nil {
			t.Fatal(err)
		}
	}
	if store.Put(ctx, "same", []byte("123456"), api.Meta{}) != quotaExceeded {
		t.Fatal("oversized replacement")
	}
	if data, err := store.Get(ctx, "same"); err != nil || string(data) != "12345" {
		t.Fatal(string(data), err)
	}
	if store.Put(ctx, "same", []byte("1"), api.Meta{}) != nil || store.Put(ctx, "other", []byte("2"), api.Meta{}) != quotaExceeded {
		t.Fatal("session count")
	}
}

func TestMemoryQuotaHTTP(t *testing.T) {
	store, err := Open(api.Storage{Type: "memory", MaxSessions: 1})
	if err != nil {
		t.Fatal(err)
	}
	s := Service{Auth: api.Auth{Mode: "none"}, Namespace: "demo", Store: store}
	put := func(id string, want int) {
		t.Helper()
		b := []byte(id)
		req := httptest.NewRequest("PUT", api.Files+"a/"+id, bytes.NewReader(b))
		req.Header.Set("Bard-Namespace", "demo")
		req.Header.Set("Bard-Node", "a")
		raw, _ := json.Marshal(api.Meta{Harness: "pi", Provider: "pi", Version: api.Digest(b), Count: 1, Size: len(b), Format: "native-jsonl"})
		req.Header.Set("Bard-Meta", string(raw))
		res := httptest.NewRecorder()
		s.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s: %d %s", id, res.Code, res.Body.String())
		}
	}
	put("first", 200)
	put("second", 507)
	put("first", 200)
}

func TestArchiveExpiryReleasesQuota(t *testing.T) {
	s, _ := Open(api.Storage{Type: "memory", MaxBytes: 4, MaxSessions: 1})
	m := s.(*memory)
	if err := m.Put(context.Background(), "first", []byte("full"), api.Meta{ExpiresAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(context.Background(), "first"); err != ErrMissing {
		t.Fatal(err)
	}
	if err := m.Put(context.Background(), "next", []byte("next"), api.Meta{}); err != nil {
		t.Fatal(err)
	}
	if m.used != 4 || len(m.entries) != 1 || len(m.expires) != 0 {
		t.Fatal("expired bytes counted")
	}
}

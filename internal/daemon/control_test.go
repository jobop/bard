package daemon

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestRegistryRetry(t *testing.T) {
	var attempts atomic.Int32
	var code atomic.Int32
	code.Store(403)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "rejected", int(code.Load()))
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { api.Reply(w, true) }))
	defer second.Close()
	client := first.Client()

	hosts := []string{strings.TrimPrefix(first.URL, "http://"), strings.TrimPrefix(second.URL, "http://")}
	d, err := New(api.Config{Servers: hosts})
	if err != nil {
		t.Fatal(err)
	}
	d.control = client
	var ok bool
	var status *api.HTTPError
	if err := d.registry("/renew", nil, &ok); !errors.As(err, &status) || status.Status != 403 {
		t.Fatal("must not retry a denial", err)
	}
	code.Store(503)
	for range 2 {
		if err := d.registry("/renew", nil, &ok); err != nil || !ok {
			t.Fatal(err)
		}
	}
	if attempts.Load() != 2 {
		t.Fatal("did not retain healthy endpoint")
	}
}

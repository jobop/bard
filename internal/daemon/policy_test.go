package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestRefreshUploadLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("since") != "v" {
			t.Error("expected conditional sync")
		}
		json.NewEncoder(w).Encode(api.Graph{Version: "v", Unchanged: true, MaxSessionUploadBytes: 5, SessionTTLSeconds: 60, CallTTLSeconds: 60})
	}))
	defer srv.Close()
	path := t.TempDir() + "/session.jsonl"
	if err := os.WriteFile(path, []byte("{\"id\":1}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := api.Config{Server: strings.TrimPrefix(srv.URL, "http://"), StoreAddress: "unused", Node: "a", Sessions: map[string]api.Spec{"fix": {Native: true, Provider: "pi", Path: path}}}
	d := &Daemon{control: srv.Client(), lib: library{cfg: c}, interval: time.Minute, graph: api.Graph{Version: "v", MaxSessionUploadBytes: 100}}
	reject := func(msg string) {
		t.Helper()
		if _, e := d.upload("a/fix"); e == nil || !strings.Contains(e.Error(), msg) {
			t.Fatalf("expected %s, got %v", msg, e)
		}
	}
	reject("policy unavailable")
	d.syncGraph()
	if !d.archiveDirty.Load() {
		t.Fatal("changed budget should wake the archive loop even on an unchanged topology")
	}
	reject("limit of 5 bytes")
	d.failed = true
	reject("policy unavailable")
}

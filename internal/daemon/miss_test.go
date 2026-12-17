package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestCoalesceInvocationMiss(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		json.NewEncoder(w).Encode(api.Graph{Version: "new", MaxSessionUploadBytes: 128, Sessions: map[string]api.Meta{"a/x": {Harness: "pi"}, "b/y": {Harness: "dsh"}}, Calls: map[string]api.Invocation{"trace/span": {Caller: "a/x", Callee: "b/y"}}})
	}))
	defer srv.Close()
	d := &Daemon{control: srv.Client(), lib: library{cfg: api.Config{Server: strings.TrimPrefix(srv.URL, "https://"), Node: "b"}}, interval: time.Minute, graph: api.Graph{Version: "old"}}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g, err := d.current(api.Query{Invocation: "trace/span"})
			if _, ok := g.Sessions["a/x"]; err != nil || !ok {
				t.Error(g, err)
			}
		}()
	}
	wg.Wait()
	if requests.Load() != 1 {
		t.Fatal(requests.Load())
	}
}

// The downstream open can reach the directory before the source confirms
// its pending shell. A first miss must not turn into a permanent empty view.
func TestFreshInvocationJoinsAfterFirstPull(t *testing.T) {
	t.Run("next refresh", func(t *testing.T) { checkFreshInvocation(t, 0, 2) })
	// The caller polls every two seconds, then batches its confirmation.
	t.Run("late confirmation", func(t *testing.T) { checkFreshInvocation(t, 2150*time.Millisecond, 3) })
}

func checkFreshInvocation(t *testing.T, delay time.Duration, wantRequests int32) {
	const tr = "11111111111111111111111111111111"
	const parent = "aaaaaaaaaaaaaaaa"
	const key = tr + "/" + parent
	start := time.Now()
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := api.Graph{Version: "pending", Sessions: map[string]api.Meta{"a/x": {Harness: "pi", Readable: true}, "b/y": {Harness: "dsh"}}}
		if requests.Add(1) > 1 && time.Since(start) >= delay {
			g.Version = "joined"
			g.Calls = map[string]api.Invocation{key: {Caller: "a/x", Callee: "b/y"}}
		}
		json.NewEncoder(w).Encode(g)
	}))
	defer srv.Close()
	cfg := api.Config{Server: strings.TrimPrefix(srv.URL, "https://"), Node: "b"}
	d, err := New(cfg, srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone())
	if err != nil {
		t.Fatal(err)
	}
	d.control = srv.Client()
	path := filepath.Join(t.TempDir(), "checkpoint")
	e := api.Observation{Kind: "open", Harness: "dsh", Session: "b/y", Trace: tr, Parent: parent, Span: "bbbbbbbbbbbbbbbb", RecordedAt: time.Now().Unix()}
	scope, _ := json.Marshal([]any{1, cfg.Node, cfg.Namespace, cfg.Auth, cfg.Server, cfg.Servers, cfg.CA, cfg.Cert, cfg.AutoPublish, cfg.Sessions})
	data, _ := json.Marshal(map[string]any{"Scope": api.Digest(scope), "Events": []api.Observation{e}})
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = d.Discovery.Recover(path); err != nil {
		t.Fatal(err)
	}
	q := api.Query{Op: "upstream", Invocation: key, UpstreamDisabled: true}
	v, err := d.dispatch(q)
	if err != nil || v.(api.Graph).UpstreamStatus != "disabled" || requests.Load() != 0 {
		t.Fatal(v, err, requests.Load())
	}
	q.UpstreamDisabled = false
	v, err = d.dispatch(q)
	if err != nil || v.(api.Graph).UpstreamStatus != "available" || requests.Load() != wantRequests {
		t.Fatal(v, err, requests.Load())
	}
}

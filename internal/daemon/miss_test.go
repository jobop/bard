package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

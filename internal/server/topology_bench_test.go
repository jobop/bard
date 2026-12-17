package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Ignore network and client-side parsing to isolate the registry's read path.
type topologySink struct {
	header http.Header
	size   int
}

func (w *topologySink) Header() http.Header { return w.header }
func (w *topologySink) WriteHeader(code int) {
	if code != http.StatusOK {
		panic(code)
	}
}
func (w *topologySink) Write(p []byte) (int, error) { w.size = len(p); return len(p), nil }

func BenchmarkTopologyHTTP(b *testing.B) {
	for _, mode := range []string{"full", "since", "events"} {
		b.Run(mode, func(b *testing.B) {
			s, err := New(api.Config{Auth: api.Auth{Mode: "none"}})
			if err != nil {
				b.Fatal(err)
			}
			now := time.Now()
			for i := range 128 {
				node := fmt.Sprintf("load%d", i)
				r := api.Registration{Address: "127.0.0.1:19000", Sessions: map[string]api.Meta{node + "/work": {Harness: "pi", Provider: "pi", Version: strings.Repeat("f", 64), Description: "inventory approval", Metadata: api.Metadata{"group": "test"}, ExpiresAt: now.Unix() + 3600, StartedAt: now.Unix()}}}
				if mode == "events" {
					trace := fmt.Sprintf("%032x", i/2+1)
					ev := api.Observation{Session: node + "/work", Kind: "open", Trace: trace, Span: "0000000000000001", Harness: "pi", RecordedAt: now.Unix()}
					if i%2 == 0 {
						r.Observations = append(r.Observations, ev)
						ev.Kind, ev.Parent, ev.Span, ev.Sequence = "dispatch", ev.Span, "0000000000000002", 1
					} else {
						ev.Parent, ev.Span = "0000000000000002", "0000000000000003"
					}
					r.Observations = append(r.Observations, ev)
				}
				s.nodes["load/"+node] = lease{Registration: r, until: now.Add(time.Hour)}
			}
			path := "/topology"
			if mode == "since" {
				path += fmt.Sprintf("?since=%d-0", epoch)
			}
			req := httptest.NewRequest("POST", path, nil)
			req.Header.Set("Bard-Namespace", "load")
			req.Header.Set("Bard-Node", "load0")
			s.ServeHTTP(httptest.NewRecorder(), req)
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				w := &topologySink{header: make(http.Header)}
				for pb.Next() {
					s.ServeHTTP(w, req)
				}
				if w.size > 0 && (w.size < 1000) != (mode == "since") {
					b.Error("unexpected reply size", w.size)
				}
			})
		})
	}
}

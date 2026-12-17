package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestPostprocessSync(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests > 1 && requests < 4 && r.URL.Query().Get("since") != "raw" {
			t.Error("sent local version to server")
		}
		if requests == 4 && r.URL.Query().Get("since") != "" {
			t.Error("expected full resync after failed postprocessing")
		}
		g := api.Graph{Version: "raw", MaxSessionUploadBytes: 100}
		if requests == 2 {
			g.Unchanged = true
			api.Reply(w, g)
			return
		}
		m := api.Meta{Harness: "pi", Readable: true, Metadata: api.Metadata{"team": "red"}}
		if requests == 3 {
			g.Version = "rejected"
			for i := range 31 {
				m.Metadata[string(rune('A'+i%26))+string(rune('A'+i/26))] = "x"
			}
		}
		g.Sessions = map[string]api.Meta{"a/s": m}
		api.Reply(w, g)
	}))
	defer srv.Close()
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Server: strings.TrimPrefix(srv.URL, "http://"), Node: "n", Namespace: "demo",
		TopologyPostprocessors: []api.Plugin{{Name: "set", Options: json.RawMessage(`{"values":{"extra":"ok"}}`)}}}
	d, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		d.syncGraph()
		g, err := d.topology()
		if err != nil || g.Stale != (i == 3) || g.Version == "raw" || g.Version == "" || d.remoteVersion != "raw" || g.Sessions["a/s"].Metadata["extra"] != "ok" || len(g.Sessions["a/s"].Metadata) != 2 {
			t.Fatal(i, g, err)
		}
	}
}

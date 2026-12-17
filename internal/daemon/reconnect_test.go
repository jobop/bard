package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestReconnectReplacesDeletedCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("since") == "before" {
			http.Error(w, "offline", 503)
			return
		}
		api.Reply(w, api.Graph{Version: "after", Sessions: map[string]api.Meta{"a/new": {Harness: "pi"}}, Calls: map[string]api.Invocation{"new": {Callee: "a/new"}}})
	}))
	defer srv.Close()
	d, err := New(api.Config{Node: "a", Namespace: "test", Server: strings.TrimPrefix(srv.URL, "http://"), Auth: api.Auth{Mode: "none"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.fetched = time.Now()
	d.graph = api.Graph{Version: "before", Sessions: map[string]api.Meta{"a/old": {}}, Calls: map[string]api.Invocation{"expired": {ExpiresAt: 1}, "old": {Callee: "a/old"}}}
	d.syncGraph()
	g, err := d.topology()
	if err != nil || !g.Stale || len(g.Calls) != 1 || g.Calls["old"].Callee != "a/old" {
		t.Fatal(g, err)
	}
	d.syncGraph()
	g, err = d.topology()
	if err != nil || g.Stale || g.Version != "after" || len(g.Calls) != 1 || len(g.Sessions) != 1 || g.Calls["new"].Callee != "a/new" {
		t.Fatal(g, err)
	}
}

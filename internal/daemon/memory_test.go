package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestLoadOptOutBeforeSyncOrCache(t *testing.T) {
	enabled := false
	d, err := New(api.Config{Auth: api.Auth{Mode: "none"}, LoadUpstream: &enabled}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := api.Query{Op: "upstream", Invocation: "cold"}
	v, err := d.dispatch(q)
	if err != nil {
		t.Fatal(err)
	}
	if g := v.(api.Graph); g.UpstreamStatus != "disabled" || len(g.Sessions)+len(g.Edges)+len(g.Calls) != 0 {
		t.Fatal(g)
	}
	q.Op, q.Session, q.Version = "fetch", "a/doc", "known"
	for _, q.Invocation = range []string{"cold", ""} {
		if _, err := d.dispatch(q); !errors.Is(err, api.ErrLoadDisabled) {
			t.Fatal(err)
		}
	}
}

func TestMixedPublication(t *testing.T) {
	d, err := New(api.Config{Node: "b", Auth: api.Auth{Mode: "none"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.fetched = time.Now()
	d.graph = api.Graph{
		Sessions: map[string]api.Meta{"b/user": {}, "a/root": {Retrieval: "observed"}, "a/doc": {Readable: true}},
		Calls: map[string]api.Invocation{
			"one": {Callee: "b/user", Caller: "a/root"},
			"two": {Callee: "b/user", Caller: "a/root", Prior: []string{"a/doc"}},
		},
	}
	for key, want := range map[string]string{"one": "no_readable_sessions", "two": "available"} {
		v, err := d.dispatch(api.Query{Op: "upstream", Invocation: key})
		if err != nil {
			t.Fatal(err)
		}
		g := v.(api.Graph)
		if g.UpstreamStatus != want || g.Sessions["a/root"].Readable || g.Sessions["a/doc"].Readable != (key == "two") {
			t.Fatal(g)
		}
	}
}

func TestPublishOptOut(t *testing.T) {
	off := false
	d, err := New(api.Config{Node: "a", Namespace: "demo", Auth: api.Auth{Mode: "none"}, PublishSessions: &off}, nil)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "bard.sock")
	if err := d.RecoverSources(socket); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(socket + ".sources.db"); !os.IsNotExist(err) {
		t.Fatal("opened source index", err)
	}
	d.lib.items["a/doc"] = &snapshot{meta: api.Meta{Version: "old"}}
	if rows, err := d.catalog(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := d.upload("a/doc"); !errors.Is(err, api.ErrPublishDisabled) {
		t.Fatal(err)
	}
	if _, err := d.finalize(context.Background(), api.Query{Session: "a/doc"}); !errors.Is(err, api.ErrPublishDisabled) {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, api.Files+"a/doc", nil)
	r.Header.Set("Bard-Node", "b")
	r.Header.Set("Bard-Namespace", "demo")
	d.Remote(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}

func TestInvocationReadPolicyAfterRestart(t *testing.T) {
	c := api.Config{Node: "b", Namespace: "test", Auth: api.Auth{Mode: "none"}}
	path := filepath.Join(t.TempDir(), "view")
	disabled := "11111111111111111111111111111111/1111111111111111"
	enabled := "11111111111111111111111111111111/2222222222222222"
	m := api.Meta{Harness: "pi", Provider: "pi", Version: api.Digest(nil), Count: 1, Readable: true}
	g := api.Graph{Version: "one", RetentionSeconds: api.DefaultRetention, Sessions: map[string]api.Meta{"a/root": m, "b/shared": m},
		Calls: map[string]api.Invocation{
			disabled: {Caller: "a/root", Callee: "b/shared", UpstreamDisabled: true},
			enabled:  {Caller: "a/root", Callee: "b/shared"},
		},
	}
	for _, restart := range []bool{false, true} {
		d, err := New(c, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.RecoverTopology(path); err != nil {
			t.Fatal(err)
		}
		if !restart {
			var buf bytes.Buffer
			if err = api.WriteDirectory(&buf, g, nil); err != nil {
				t.Fatal(err)
			}
			if err = d.ingest(&buf, nil); err != nil {
				t.Fatal(err)
			}
		}
		for key, want := range map[string]string{disabled: "disabled", enabled: "available"} {
			v, err := d.dispatch(api.Query{Op: "upstream", Invocation: key})
			if err != nil || v.(api.Graph).UpstreamStatus != want {
				t.Fatal(restart, v, err)
			}
		}
		if _, err = d.dispatch(api.Query{Op: "fetch", Session: "a/root", Invocation: disabled}); !errors.Is(err, api.ErrLoadDisabled) {
			t.Fatal(err)
		}
		d.Close()
	}
}

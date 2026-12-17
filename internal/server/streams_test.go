package server

import (
	"github.com/jobop/bard/internal/api"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNamespaceStreamRestart(t *testing.T) {
	cfg := api.Config{Catalog: t.TempDir() + "/catalog", Auth: api.Auth{Mode: "none"}, CallTTLSeconds: 30}
	open := func() *Registry {
		t.Helper()
		r, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.LoadCatalog(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	reg := api.Registration{Stamp: 1}
	for _, ns := range []string{"red", "blue"} {
		w := httptest.NewRecorder()
		r.registerStream(w, httptest.NewRequest("POST", "/register", nil), "one", ns, reg, 0, true)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	until := r.nodes["red/one"].until.UnixMicro()
	if _, err := r.streams.Exec("UPDATE streams SET until_us=0 WHERE id='blue/one'"); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = open()
	defer r.Close()
	if len(r.nodes) != 1 || r.nodes["red/one"].until.UnixMicro() != until {
		t.Fatal("expired or renewed stream", r.nodes)
	}
	if _, err := r.streams.Exec("PRAGMA query_only=1"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	reg.Stamp = 2
	r.registerStream(w, httptest.NewRequest("POST", "/register", nil), "one", "red", reg, 1, true)
	if w.Code != 503 || r.nodes["red/one"].Stamp != 1 {
		t.Fatal("failed write became visible")
	}
	if _, err := r.streams.Exec("PRAGMA query_only=0"); err != nil {
		t.Fatal(err)
	}
	r.reclaim(time.Now().Add(time.Minute))
	if len(r.nodes) != 0 {
		t.Fatal("expired stream retained")
	}
	var n int
	if err := r.streams.QueryRow("SELECT count(*) FROM streams").Scan(&n); err != nil || n != 0 {
		t.Fatal("expired disk rows", n, err)
	}
}

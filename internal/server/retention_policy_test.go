package server

import (
	"github.com/jobop/bard/internal/api"
	"testing"
)

func TestRetentionIsIndependentOfCompletion(t *testing.T) {
	s, err := New(api.Config{})
	if err != nil || s.cfg.RetentionSeconds != 259200 {
		t.Fatal(err)
	}
	for _, received := range []bool{false, true} {
		rows := completedCall()
		if !received {
			rows = rows[:3]
		} else {
			rows[3].RecordedAt = 259209
		}
		g := api.Graph{Sessions: map[string]api.Meta{}}
		joinCalls(&g, rows, s.cfg.RetentionSeconds)
		before, _ := g.Active(259210)
		after, _ := g.Active(259211)
		if len(before.Calls) != 1 || len(after.Calls) != 0 {
			t.Fatal(received, before, after)
		}
	}
	for _, bad := range []int64{-1, 31536001} {
		if _, err := New(api.Config{RetentionSeconds: bad}); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestCatalogCollectionKeepsNewerSessions(t *testing.T) {
	cfg := api.Config{Catalog: t.TempDir() + "/catalog", Archives: map[string]string{"test": "store"}}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.saved = map[string]archived{
		"test/a/old": {Meta: api.Meta{Harness: "pi", Version: "old", ExpiresAt: 10}},
		"test/a/new": {Meta: api.Meta{Harness: "pi", Version: "new", ExpiresAt: 20}},
	}
	if err = r.collect(10); err != nil {
		t.Fatal(err)
	}
	if r.revisions["test"] != 1 {
		t.Fatal(r.revisions)
	}
	if err = r.LoadCatalog(); err != nil || len(r.saved) != 1 || r.saved["test/a/new"].Meta.Version != "new" {
		t.Fatal(r.saved, err)
	}
}

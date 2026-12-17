package server

import (
	"encoding/json"
	"github.com/jobop/bard/internal/api"
	"strings"
	"testing"
	"time"
)

func TestRetentionIsIndependentOfCompletion(t *testing.T) {
	s, err := New(api.Config{})
	if err != nil || s.cfg.SessionTTLSeconds != 259200 {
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
		joinCalls(&g, rows, s.cfg.SessionTTLSeconds)
		before, _ := g.Active(259210)
		after, _ := g.Active(259211)
		if len(before.Calls) != 1 || len(after.Calls) != 0 {
			t.Fatal(received, before, after)
		}
	}
	for _, bad := range []int64{-1, 31536001} {
		if _, err := New(api.Config{SessionTTLSeconds: bad}); err == nil {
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
		"test/a/old": {Open: true, Meta: api.Meta{Harness: "pi", Version: "old", ExpiresAt: 10}},
		"test/a/new": {Open: true, Meta: api.Meta{Harness: "pi", Version: "new", ExpiresAt: 20}},
	}
	if err = r.collect(10); err != nil {
		t.Fatal(err)
	}
	if r.revisions["test"] != 1 {
		t.Fatal(r.revisions)
	}
	t.Cleanup(r.Close)
	if err = r.LoadCatalog(); err != nil || len(r.saved) != 1 || r.saved["test/a/new"].Meta.Version != "new" {
		t.Fatal(r.saved, err)
	}
}

func TestSeparateRetentionAndLazyCollection(t *testing.T) {
	if _, err := New(api.Config{CallTTLSeconds: 21, SessionTTLSeconds: 20}); err == nil {
		t.Fatal("shorter session TTL accepted")
	}
	r, err := New(api.Config{Auth: api.Auth{Mode: "none"}, CallTTLSeconds: 5, SessionTTLSeconds: 20, Archives: map[string]string{"test": "store"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	rows := completedCall()
	for i := range rows {
		rows[i].RecordedAt += now - 18
	}
	r.nodes["test/a"] = lease{Registration: api.Registration{Observations: rows}, until: time.Unix(now+60, 0)}
	m := api.Meta{StartedAt: now - 10, Version: strings.Repeat("a", 64), Harness: "pi", Provider: "pi", Size: 1, Count: 1, Retrieval: "http", Address: "store"}
	pub := api.Publication{Session: "a/root", Meta: m}
	data, _ := json.Marshal(pub)
	localRequest(t, r, "a", "/publish", string(data), 200)
	for _, path := range []string{"/topology", "/topology/related"} {
		var g api.Graph
		raw := localRequest(t, r, "a", path, "null", 200)
		if err := json.Unmarshal([]byte(raw), &g); err != nil || len(g.Calls) != 0 || g.Sessions["a/root"].ExpiresAt != now+10 || g.CallTTLSeconds != 5 || g.SessionTTLSeconds != 20 {
			t.Fatal(path, raw, err)
		}
	}
	if len(r.saved) != 1 {
		t.Fatal("valid session removed")
	}
	r.reclaim(time.Unix(now+10, 0))
	if len(r.saved) != 0 {
		t.Fatal("expired session retained")
	}
	expiry := streamExpiry(api.Registration{Observations: rows}, time.Unix(now+100, 0), 5, 20)
	if expiry.Unix() != now {
		t.Fatal("replay changed deadline", expiry)
	}
}

func TestPublicationRespectsStoreDeadline(t *testing.T) {
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, CallTTLSeconds: 10, SessionTTLSeconds: 100, Archives: map[string]string{"test": "store"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Unix()
	meta := api.Meta{StartedAt: now - 10, ExpiresAt: now + 30, Version: api.Digest([]byte("1")), Revision: 1, Format: "session-json", Size: 1, Count: 1, Harness: "x-work", Provider: "x-work", Address: "store", Retrieval: "http"}
	check := func(want int64) {
		t.Helper()
		body, err := json.Marshal(api.Publication{Session: "a/task", Meta: meta})
		if err != nil {
			t.Fatal(err)
		}
		localRequest(t, s, "a", "/publish", string(body), 200)
		var view api.Graph
		raw := localRequest(t, s, "a", "/topology", "null", 200)
		if err := json.Unmarshal([]byte(raw), &view); err != nil || view.Sessions["a/task"].ExpiresAt != want {
			t.Fatal(err, raw)
		}
	}
	check(now + 30)
	meta.ExpiresAt = now + 200
	check(now + 30)
	meta.Revision++
	check(now + 90)
}

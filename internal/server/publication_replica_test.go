package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func replicaPublication(session string, revision int64, events ...api.Observation) api.Publication {
	return api.Publication{Session: session, Evidence: events, Meta: api.Meta{
		Version: api.Digest([]byte(session)), Revision: revision, Count: 1, Size: 1,
		Format: "session-json", Harness: "x-app", Provider: "x-app", Retrieval: "http", Address: "archive:7401",
	}}
}

func requestJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReplicaConfirmsOnlyCommittedEvidence(t *testing.T) {
	s := replicaWithLimit(t, t.TempDir(), "policy", false, 8)
	now := time.Now().Unix()
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := api.Observation{Session: "a/root", Harness: "x-app", Kind: "open", Trace: trace, Span: "1111111111111111", RecordedAt: now}
	d := root
	d.Kind, d.Span, d.Parent, d.Sequence = "dispatch", "2222222222222222", root.Span, 1
	child := root
	child.Session, child.Span, child.Parent = "b/work", "3333333333333333", d.Span
	pub := replicaPublication(child.Session, 1, child)
	check := api.ArchiveCheck{Session: pub.Session, Version: pub.Meta.Version, SnapshotOnly: true}
	confirm := func(want bool) {
		t.Helper()
		s.shared.healthy.Store(time.Now().UnixNano())
		got := localRequest(t, s, "b", "/archive-check", requestJSON(t, check), 200)
		if strings.TrimSpace(got) != requestJSON(t, want) {
			t.Fatalf("check %+v returned %s, want %v", check, got, want)
		}
	}
	commit := func(session string, rev int64) {
		t.Helper()
		rows, err := readLocal(s.shared.local, "pending WHERE k=?", 0, "archives/test/"+session)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		rows[0].rev = rev
		if err = s.mergeDirectory(false, rows); err != nil {
			t.Fatal(err)
		}
	}
	localRequest(t, s, "b", "/publish", requestJSON(t, pub), 200)
	confirm(false)
	commit(pub.Session, 1)
	localRequest(t, s, "other", "/register", firstReport, 200)
	confirm(true)
	check.SnapshotOnly = false
	check.Calls = map[string]api.Invocation{trace + "/" + d.Span: {Caller: root.Session, Callee: child.Session}}
	localRequest(t, s, "a", "/publish", requestJSON(t, replicaPublication(root.Session, 1, root, d)), 200)
	confirm(false)
	commit(root.Session, 2)
	confirm(true)
	pub.Meta.Revision++
	pub.Meta.Version = api.Digest([]byte("pending replacement"))
	localRequest(t, s, "b", "/publish", requestJSON(t, pub), 200)
	confirm(true)
	check.Version = pub.Meta.Version
	confirm(false)
}

// Use the disposable MySQL connection from TestMySQLTCP, but drive each
// replica's pulls and writes explicitly so a stale read is deterministic.
func testReplicaArchiveAdmission(t *testing.T, shared *cluster) {
	ctx := context.Background()
	replica := func() *Registry {
		s := isolatedReplica(t, t.TempDir(), shared.policy, false)
		s.shared.db, s.shared.maxArchivedSessions = shared.db, 1
		return s
	}
	a, b := replica(), replica()
	pub := replicaPublication("a/task", 2)
	now := time.Now().Unix()
	pub.Meta.StartedAt, pub.Meta.ExpiresAt = now-60, now+120
	localRequest(t, a, "a", "/publish", requestJSON(t, pub), 200)
	stale := pub
	stale.Meta.Revision--
	localRequest(t, b, "a", "/publish", requestJSON(t, stale), 409)
	stale.Meta.Revision, stale.Meta.Version = 2, api.Digest([]byte("conflict"))
	localRequest(t, b, "a", "/publish", requestJSON(t, stale), 409)
	localRequest(t, b, "a", "/publish", requestJSON(t, replicaPublication("a/extra", 1)), 507)
	replay := pub
	replay.Meta.StartedAt, replay.Meta.ExpiresAt = now, now+600
	localRequest(t, b, "a", "/publish", requestJSON(t, replay), 200)
	if err := b.syncDirectory(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := b.saved["test/a/task"].Meta.StoreReceipt(); got != pub.Meta.StoreReceipt() {
		t.Fatalf("quota admission replaced committed receipt: %+v", got)
	}
	// Simulate a delayed queued publication accepted by a third replica.
	c := replica()
	c.shared.maxArchivedSessions = 0
	localRequest(t, c, "a", "/publish", requestJSON(t, stale), 200)
	if err := c.flushPending(ctx); err != nil {
		t.Fatal(err)
	}
	if c.shared.pending.Load() != 0 || c.saved["test/a/task"].Meta.Version != pub.Meta.Version {
		t.Fatal("queued conflict did not adopt the committed descriptor")
	}
}

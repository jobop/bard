package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

// No MySQL client is installed here. Any dependency on the network in the
// registration, renewal, discovery or restart paths would fail these tests.
func isolatedReplica(t *testing.T, dir, policy string, wantWarm bool) *Registry {
	t.Helper()
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, MySQL: &api.MySQL{StateDir: dir, MaxPending: 1}})
	if err != nil {
		t.Fatal(err)
	}
	s.shared = &cluster{policy: policy}
	warm, err := s.openReplica()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shared.local.Close() })
	if warm != wantWarm {
		t.Fatalf("warm=%v, expected %v", warm, wantWarm)
	}
	if !warm {
		if err = s.mergeDirectory(true, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.shared.available.Store(true)
	return s
}

func localRequest(t *testing.T, s *Registry, n, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Bard-Node", n)
	r.Header.Set("Bard-Namespace", "test")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", n, path, w.Code, w.Body)
	}
	return w.Body.String()
}

const firstReport = `{"stamp":1,"address":"localhost:9999","sessions":{}}`

func TestIsolatedCoalescingAndReplay(t *testing.T) {
	dir := t.TempDir()
	s := isolatedReplica(t, dir, "policy", false)
	localRequest(t, s, "a", "/register", firstReport, 200)
	ver := s.shared.version("test")
	for range 25 {
		localRequest(t, s, "a", "/renew?stamp=1", "", 200)
	}
	if s.shared.version("test") != ver || s.shared.pending.Load() != 1 {
		t.Fatal("renewals changed the topology or accumulated")
	}
	localRequest(t, s, "b", "/register", firstReport, 507)
	localRequest(t, s, "a", "/archive-check", "", 503)
	got := localRequest(t, s, "a", "/topology", "", 200)
	if !strings.Contains(got, `"degraded":true`) {
		t.Fatal(got)
	}
	sent, err := readLocal(s.shared.local, "pending", 0)
	if err != nil || len(sent) != 1 {
		t.Fatal(err, len(sent))
	}
	localRequest(t, s, "a", "/register", `{"stamp":2,"address":"localhost:9998","sessions":{}}`, 200)
	localRequest(t, s, "a", "/renew?stamp=1", "", 409)
	localRequest(t, s, "a", "/register", firstReport, 409)
	if err = s.ackBatch(sent, map[string]rowChange{sent[0].key: sent[0]}); err != nil {
		t.Fatal(err)
	}
	if err = s.mergeDirectory(true, sent); err != nil {
		t.Fatal(err)
	}
	if err = s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = isolatedReplica(t, dir, "policy", true)
	if s.shared.pending.Load() != 1 || s.nodes["test/a"].Stamp != 2 {
		t.Fatal("lost new report after delayed ack, rebuild or restart")
	}
	rows, err := readLocal(s.shared.local, "pending", 0)
	if err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
	newer := rows[0]
	newer.rev = 12
	newer.data = []byte(`{"stamp":3,"address":"localhost:9997","sessions":{}}`)
	newer.until -= 1000
	if ok, err := supersedes(rows[0], newer); err != nil || ok {
		t.Fatal("old lease hid a new registration", err)
	}
	if err = s.ackBatch(rows, map[string]rowChange{newer.key: newer}); err != nil {
		t.Fatal(err)
	}
	if s.shared.pending.Load() != 0 || s.nodes["test/a"].Stamp != 3 {
		t.Fatal("did not adopt winner")
	}
	if err = s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = isolatedReplica(t, dir, "policy", true)
	if s.nodes["test/a"].Stamp != 3 {
		t.Fatal("lost clean copy on restart")
	}
	s.shared.fence()
	if s.shared.ready() {
		t.Fatal("superseded policy still ready")
	}
	s.shared.local.Close()
	isolatedReplica(t, dir, "policy", false)
	isolatedReplica(t, dir, "changed", false)
}

func TestIsolatedExpiryAndFailedWrite(t *testing.T) {
	dir := t.TempDir()
	s := isolatedReplica(t, dir, "policy", false)
	localRequest(t, s, "a", "/register", firstReport, 200)
	if _, err := s.shared.local.Exec("UPDATE pending SET until_us=1"); err != nil {
		t.Fatal(err)
	}
	s.shared.local.Close()
	s = isolatedReplica(t, dir, "policy", true)
	if len(s.nodes) != 0 || s.shared.pending.Load() != 0 {
		t.Fatal("expired lease resurrected")
	}
	localRequest(t, s, "b", "/register", firstReport, 200)
	s.shared.local.Close()
	localRequest(t, s, "b", "/register", `{"stamp":2,"address":"localhost:8888"}`, 503)
	if s.nodes["test/b"].Stamp != 1 {
		t.Fatal("failed write exposed")
	}
	localRequest(t, s, "b", "/topology", "", 200)
}

func TestReplicaRollbackOnInvalidRemoteRow(t *testing.T) {
	s := isolatedReplica(t, t.TempDir(), "policy", false)
	b, _ := json.Marshal(api.Registration{Stamp: 1})
	row := rowChange{key: "nodes/test/a", data: b, rev: 1, until: time.Now().Add(time.Minute).UnixMicro()}
	if err := s.mergeDirectory(true, []rowChange{row}); err != nil {
		t.Fatal(err)
	}
	row.data = []byte("{")
	if err := s.mergeDirectory(true, []rowChange{row}); err == nil {
		t.Fatal("malformed row accepted")
	}
	if s.nodes["test/a"].Stamp != 1 {
		t.Fatal("partial replacement")
	}
	local, err := readLocal(s.shared.local, "directory", 0)
	if err != nil || len(local) != 1 || string(local[0].data) != string(b) {
		t.Fatal("lost last good directory", err)
	}
}

func TestGroupedCommitAndLeaseOnRestart(t *testing.T) {
	dir := t.TempDir()
	s := isolatedReplica(t, dir, "policy", false)
	updates := []*localWrite{
		{id: "test/a", reg: api.Registration{Stamp: 10, Address: "localhost:9001"}},
		{id: "test/b", reg: api.Registration{Stamp: 1}},
		{id: "test/a", reg: api.Registration{Stamp: 11, Address: "localhost:9002"}},
		{id: "test/a", renew: true, stamp: "10"},
		{id: "test/a", renew: true, stamp: "11"},
	}
	s.persistGroup(updates)
	for i, code := range []int{0, 507, 0, 409, 0} {
		if updates[i].code != code {
			t.Fatalf("write %d got %d", i, updates[i].code)
		}
	}
	rows, err := readLocal(s.shared.local, "pending", 0)
	if err != nil || len(rows) != 1 || s.nodes["test/a"].Stamp != 11 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	r.rev = 7
	if err = s.mergeDirectory(false, []rowChange{r}); err != nil {
		t.Fatal(err)
	}
	localRequest(t, s, "a", "/renew?stamp=11", "", 200)
	rows, err = readLocal(s.shared.local, "pending", 0)
	if err != nil || len(rows) != 1 || rows[0].data != nil || rows[0].rev != 7 {
		t.Fatal("renewal duplicated content", rows, err)
	}
	until := rows[0].until
	if err = s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = isolatedReplica(t, dir, "policy", true)
	l := s.nodes["test/a"]
	if l.Stamp != 11 || l.revision != 7 || l.until.UnixMicro() != until {
		t.Fatal("pending lease lost", l)
	}
	localRequest(t, s, "a", "/register", `{"stamp":12,"address":"localhost:9003"}`, 200)
	if err = s.mergeDirectory(false, []rowChange{{key: r.key, rev: 7, beat: true, until: until + 10000}}); err != nil {
		t.Fatal(err)
	}
	if s.nodes["test/a"].Stamp != 12 || s.shared.pending.Load() != 1 {
		t.Fatal("old heartbeat erased a newer registration")
	}
	r.rev = 8
	r.data = []byte(`{"stamp":13,"address":"localhost:9004"}`)
	if err = s.mergeDirectory(false, []rowChange{r}); err != nil {
		t.Fatal(err)
	}
	if s.nodes["test/a"].Stamp != 13 || s.shared.pending.Load() != 0 {
		t.Fatal("new remote registration did not supersede pending write")
	}
}

func TestPendingOverlaySurvivesRemoteDeletion(t *testing.T) {
	s := isolatedReplica(t, t.TempDir(), "policy", false)
	localRequest(t, s, "a", "/register", firstReport, 200)
	if err := s.mergeDirectory(false, []rowChange{{key: "nodes/test/a", rev: 3}}); err != nil {
		t.Fatal(err)
	}
	if s.nodes["test/a"].Stamp != 1 || s.shared.pending.Load() != 1 {
		t.Fatal("tombstone removed pending registration")
	}
	if err := s.mergeDirectory(true, nil); err != nil {
		t.Fatal(err)
	}
	if s.nodes["test/a"].Stamp != 1 {
		t.Fatal("rebuild removed pending registration")
	}
}

func TestPendingCountWithIdenticalClockReadings(t *testing.T) {
	s := isolatedReplica(t, t.TempDir(), "policy", false)
	frozen := time.Now()
	clock := func() time.Time { return frozen }
	write := func(requests ...*localWrite) {
		t.Helper()
		s.persistGroupWithClock(requests, clock)
		for _, q := range requests {
			if q.code != 0 {
				t.Fatalf("write failed: %d %s", q.code, q.msg)
			}
		}
	}
	id := "test/a"
	reg := api.Registration{Stamp: 1, Address: "localhost:9999", Sessions: map[string]api.Meta{}}
	write(&localWrite{id: id, reg: reg}, &localWrite{id: id, renew: true})
	reg.Stamp = 2
	write(&localWrite{id: id, reg: reg})
	write(&localWrite{id: id, renew: true})
	var rows int64
	if err := s.shared.local.QueryRow("SELECT COUNT(*) FROM pending").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || s.shared.pending.Load() != rows || s.nodes[id].Stamp != 2 {
		t.Fatalf("pending=%d, persisted=%d, stamp=%d", s.shared.pending.Load(), rows, s.nodes[id].Stamp)
	}
}

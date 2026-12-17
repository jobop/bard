package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestReplicaConditionalDelta(t *testing.T) {
	dir := t.TempDir()
	s := isolatedReplica(t, dir, "delta", false)
	localRequest(t, s, "a", "/register", firstReport, 200)
	var prev api.Registration
	if err := json.Unmarshal([]byte(firstReport), &prev); err != nil {
		t.Fatal(err)
	}
	next := api.Registration{Stamp: 2, Sessions: map[string]api.Meta{"a/new": {Harness: "pi", Provider: "pi", Version: api.Digest(nil), Count: 1, StartedAt: time.Now().Unix()}}}
	patch, ok := api.DiffRegistration(prev, next)
	if !ok {
		t.Fatal("no delta")
	}
	send := func(p api.RegistrationDelta, status int) {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		localRequest(t, s, "a", "/register/delta", string(data), status)
	}
	damaged := patch
	damaged.Digest = api.Digest(nil)
	send(damaged, 409)
	if s.nodes["test/a"].Stamp != 1 {
		t.Fatal("corruption committed")
	}
	send(patch, 200)
	send(patch, 409)
	// A competing write in a grouped transaction must fence a stale patch.
	q := localWrite{base: 1, reg: api.Registration{Stamp: 3}}
	q.prepare(s.nodes["test/a"], time.Now())
	if q.code != 409 {
		t.Fatal("stale base accepted")
	}
	if err := s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = isolatedReplica(t, dir, "delta", true)
	if s.nodes["test/a"].Stamp != 2 || s.nodes["test/a"].Sessions["a/new"].Count != 1 {
		t.Fatal("lost merged registration")
	}
}

func TestReplicaEventDeltaDoesNotReplaceHistory(t *testing.T) {
	dir := t.TempDir()
	s := replicaWithLimit(t, dir, "delta", false, 8)
	e := api.Observation{Session: "a/root", Harness: "pi", Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Span: "1111111111111111", RecordedAt: time.Now().Unix(), Kind: "open"}
	d := e
	d.Kind, d.Parent, d.Span, d.Sequence = "dispatch", e.Span, "2222222222222222", 1
	first := api.Registration{Stamp: 1, Sessions: map[string]api.Meta{}, Observations: []api.Observation{e}}
	next := api.Registration{Stamp: 2, Sessions: first.Sessions, Observations: []api.Observation{e, d}}
	send := func(path string, v any, want int) {
		t.Helper()
		b, _ := json.Marshal(v)
		localRequest(t, s, "a", path, string(b), want)
	}
	send("/register", first, 200)
	patch, ok := api.DiffRegistration(first, next)
	if !ok {
		t.Fatal("no patch")
	}
	send("/register/delta", patch, 200)
	if len(s.nodes["test/a"].report) != 2 || len(s.nodes) != 3 {
		t.Fatal("lost delta or unbounded rows")
	}
	if err := s.shared.local.Close(); err != nil {
		t.Fatal(err)
	}
	s = replicaWithLimit(t, dir, "delta", true, 8)
	later := api.Registration{Stamp: 3, Sessions: first.Sessions, Observations: []api.Observation{d}}
	patch, ok = api.DiffRegistration(next, later)
	if !ok {
		t.Fatal("no patch")
	}
	send("/register/delta", patch, 409)
	send("/register", later, 200)
	if len(s.nodes) != 3 {
		t.Fatal("lost original event after full retry")
	}
}

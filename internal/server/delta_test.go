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
	next := api.Registration{Address: prev.Address, Stamp: 2, Sessions: map[string]api.Meta{"a/new": {Harness: "pi", Provider: "pi", Version: api.Digest(nil), Count: 1, StartedAt: time.Now().Unix()}}}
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
	q.prepare(s.nodes["test/a"], time.Now(), false)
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

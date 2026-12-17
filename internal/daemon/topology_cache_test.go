package daemon

import (
	"os"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestRecoverTopologyIdentityAndAge(t *testing.T) {
	path := t.TempDir() + "/d.sock.topology"
	build := func(namespace string) *Daemon {
		d, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Node: "n", Server: "localhost:90", Namespace: namespace}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		if err = d.RecoverTopology(path); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := build("mine")
	now := time.Now()
	g := api.Graph{SessionTTLSeconds: 300, Version: "before", Sessions: map[string]api.Meta{
		"a/old": {Harness: "pi", ExpiresAt: 1}, "a/new": {Harness: "pi", ExpiresAt: now.Unix() + 100},
	}}
	if err := d.saveTopology(g, now); err != nil {
		t.Fatal(err)
	}
	if _, err := build("other").topology(); err == nil {
		t.Fatal("wrong namespace")
	}
	got, err := build("mine").topology()
	if err != nil || !got.Stale || len(got.Sessions) != 1 || got.Sessions["a/new"].Harness != "pi" {
		t.Fatal(got, err)
	}
	if err := d.saveTopology(g, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := build("mine").topology(); err == nil {
		t.Fatal("old checkpoint restored")
	}
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	var broken Daemon
	defer broken.Close()
	if err = broken.RecoverTopology(path); err == nil {
		t.Fatal("bad checkpoint")
	}
}

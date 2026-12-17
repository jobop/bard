package discovery

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

func TestRestartBeforeRemoteConfirmation(t *testing.T) {
	const tr = "11111111111111111111111111111111"
	const root = "1111111111111111"
	const span = "2222222222222222"
	cfg := api.Config{Node: "a", Namespace: "t", AutoPublish: map[string]api.Source{"pi": {Path: "private"}}}
	path := t.TempDir() + "/state"
	start := func() *Buffer {
		b := New(cfg)
		if err := b.Recover(path); err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := start()
	id := "a/otel-" + api.Digest([]byte("pi\x00native"))[:32]
	e := api.Observation{Trace: tr, Span: root, Harness: "pi", Session: id, Kind: "open", RecordedAt: 123}
	b.record(e, "native")
	b.stage(candidate{trace: tr, span: span, root: root, start: 1, end: 2})
	b.stage(candidate{trace: tr, span: "3333333333333333", root: root, start: 3})
	old := b.shell.items[tr+"/3333333333333333"]
	old.expires = time.Now().Add(-time.Second)
	b.shell.items[tr+"/3333333333333333"] = old
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || !localfs.Private(path, st) {
		t.Fatal("unsafe checkpoint")
	}
	b = start()
	if !b.Recovered || len(b.Bindings()) != 1 || len(b.shell.items) != 1 {
		t.Fatal("lost state or revived stale candidates")
	}
	if rows, _ := b.Snapshot(); len(rows) != 1 || rows[0].RecordedAt != 123 {
		t.Fatal(rows)
	}
	b.Confirm(nil, tr+"/"+span)
	rows, _ := b.Snapshot()
	if len(rows) != 3 || rows[2].Kind != "receive" {
		t.Fatal(rows)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	b = start()
	b.record(e, "native")
	if rows, _ = b.Snapshot(); len(rows) != 3 {
		t.Fatal("duplicate after replay")
	}
	cfg.Namespace = "other"
	if b = start(); b.Recovered || len(b.Bindings()) != 0 {
		t.Fatal("leaked state across namespaces")
	}
}

func TestLateShellConfirmationKeepsOriginalDispatchTime(t *testing.T) {
	const tr = "11111111111111111111111111111111"
	const root = "aaaaaaaaaaaaaaaa"
	const span = "bbbbbbbbbbbbbbbb"
	cfg := api.Config{Node: "a"}
	path := t.TempDir() + "/state"
	b := New(cfg)
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	b.record(api.Observation{Trace: tr, Span: root, Harness: "pi", Session: "a/main", Kind: "open"}, "")
	c := candidate{trace: tr, root: root, span: span, start: 1}
	b.stage(c)
	key := tr + "/" + span
	pending := b.shell.items[key]
	pending.dispatched -= 120
	b.shell.items[key] = pending
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	b = New(cfg)
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	c.end = 2
	b.stage(c)
	b.Confirm(nil, key)
	rows, _ := b.Snapshot()
	if len(rows) != 3 || rows[1].RecordedAt != pending.dispatched || rows[2].RecordedAt <= rows[1].RecordedAt {
		t.Fatal(rows)
	}
}

func TestRejectDamagedCheckpointAtomically(t *testing.T) {
	cfg := api.Config{Node: "a", AutoPublish: map[string]api.Source{"pi": {}}}
	path := t.TempDir() + "/state"
	src := New(cfg)
	if err := src.Recover(path); err != nil {
		t.Fatal(err)
	}
	const trace = "11111111111111111111111111111111"
	id := "a/otel-" + api.Digest([]byte("pi\x00native"))[:32]
	event := api.Observation{Trace: trace, Span: "1111111111111111", Kind: "open", Session: id, Harness: "pi", RecordedAt: 123}
	bind := Binding{id, "pi", "native"}
	item := pendingShell{Trace: trace, Root: event.Span, Span: "2222222222222222", Start: 1, Expires: time.Now().Add(time.Minute)}
	for name, data := range map[string]any{
		"null": nil, "missing scope": checkpoint{},
		"duplicate event":   checkpoint{Scope: src.scope, Sources: src.sources, Events: []api.Observation{event, event}},
		"duplicate binding": checkpoint{Scope: src.scope, Sources: src.sources, Bindings: []Binding{bind, bind}},
		"duplicate shell":   checkpoint{Scope: src.scope, Sources: src.sources, Pending: []pendingShell{item, item}},
		"partial state":     checkpoint{Scope: src.scope, Sources: src.sources, Events: []api.Observation{event}, Bindings: []Binding{bind}, Pending: []pendingShell{item, {Expires: item.Expires}}},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			dst := New(cfg)
			if err = dst.Recover(path); err == nil {
				t.Error("accepted damaged checkpoint")
			}
			if len(dst.events)+len(dst.bindings)+len(dst.shell.items) != 0 {
				t.Error("published partial state")
			}
		})
	}
}

func TestSessionReentryUsesANewDeadline(t *testing.T) {
	cfg := api.Config{Node: "a", Sessions: map[string]api.Spec{"x": {}}}
	b := New(cfg)
	path := t.TempDir() + "/checkpoint"
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	if at := b.Starts(100, 8)["a/x"]; at != 100 {
		t.Fatal(at)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	b = New(cfg)
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	if b.Policy() != 8 || b.Starts(109, 8)["a/x"] != 100 {
		t.Fatal("restart extended an expired session")
	}
	e := api.Observation{Session: "a/x", Kind: "open", Trace: "a", Span: "b", RecordedAt: 112}
	b.record(e, "")
	if at := b.Starts(112, 8)["a/x"]; at != 112 {
		t.Fatal(at)
	}
	e.Span = "c"
	e.Kind = "receive"
	e.RecordedAt = 119
	b.record(e, "")
	if at := b.Starts(119, 8)["a/x"]; at != 112 {
		t.Fatal("receipt extended session", at)
	}
}

func TestPrivateSessionKeepsCallWithoutBindingNativeFile(t *testing.T) {
	off := false
	cfg := api.Config{
		Node: "a", Namespace: "t", PublishSessions: &off,
		AutoPublish: map[string]api.Source{"pi": {Path: "private", AutoArchive: true}},
	}
	b := New(cfg)
	path := t.TempDir() + "/state"
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	e := api.Observation{
		Trace: "11111111111111111111111111111111", Span: "2222222222222222",
		Harness: "pi", Session: "a/otel-" + api.Digest([]byte("pi\x00native"))[:32],
		Kind: "open", RecordedAt: time.Now().Unix(),
	}
	b.record(e, "native")
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	// Re-enabling publication must not create a file binding merely by
	// replaying call history collected while publication was disabled.
	cfg.PublishSessions = nil
	resumed := New(cfg)
	if err := resumed.Recover(path); err != nil {
		t.Fatal(err)
	}
	for _, buffer := range []*Buffer{b, resumed} {
		rows, _ := buffer.Snapshot()
		if len(buffer.Bindings()) != 0 || len(rows) != 1 || rows[0].Session != e.Session {
			t.Fatal(buffer.Bindings(), rows)
		}
	}
}

package discovery

import (
	"fmt"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestDeferredShell(t *testing.T) {
	const tr = "11111111111111111111111111111111"
	const root = "aaaaaaaaaaaaaaaa"
	const span = "bbbbbbbbbbbbbbbb"
	b := New(api.Config{Node: "a"})
	b.record(api.Observation{Trace: tr, Span: root, Session: "a/main", Harness: "pi", Kind: "open"}, "native")
	b.Snapshot()
	c := candidate{trace: tr, root: root, span: span, start: 1, end: 3}
	b.stage(c)
	c.end = 0
	b.stage(c)
	for i := 1; i <= 300; i++ {
		b.stage(candidate{trace: tr, root: root, span: fmt.Sprintf("%016x", i), start: 4, end: 5})
	}
	if rows, dirty := b.Snapshot(); dirty || len(rows) != 1 || len(b.Evidence("a/main")) != 1 {
		t.Fatal("ordinary command reached registration or archive")
	}
	b.Confirm(nil, "other/"+span)
	if _, dirty := b.Snapshot(); dirty {
		t.Fatal("matched wrong trace")
	}
	if len(b.Changes()) != 0 {
		t.Fatal("ordinary shells or unrelated traces woke the reporter")
	}
	b.Confirm(nil, tr+"/"+span)
	if len(b.Changes()) != 1 {
		t.Fatal("matched dispatch did not wake the reporter")
	}
	rows, dirty := b.Snapshot()
	if !dirty || len(rows) != 3 || rows[1].Span != span || rows[2].Parent != span || rows[2].Sequence != 3 {
		t.Fatal(rows)
	}
	c.end = 3
	b.stage(c)
	if rows, dirty = b.Snapshot(); dirty || len(rows) != 3 {
		t.Fatal("duplicate delivery changed registration")
	}
}

func TestLocalConfirmationAndExpiry(t *testing.T) {
	b := New(api.Config{})
	b.record(api.Observation{Trace: "t", Span: "r", Session: "a/x", Kind: "open"}, "")
	b.record(api.Observation{Trace: "t", Parent: "d", Span: "b", Session: "a/y", Kind: "open"}, "")
	c := candidate{trace: "t", span: "d", root: "r", start: 5}
	b.stage(c)
	if rows, _ := b.Snapshot(); len(rows) != 3 || rows[2].Kind != "dispatch" {
		t.Fatal(rows)
	}
	c.end = 8
	b.stage(c)
	if rows, _ := b.Snapshot(); len(rows) != 4 || rows[3].Sequence != 8 {
		t.Fatal(rows)
	}
	for i := 0; i <= maxShell; i++ {
		b.stage(candidate{trace: "t", span: fmt.Sprint(i), root: "r", start: 11})
	}
	if len(b.shell.items) != maxShell || len(b.shell.order) != maxShell {
		t.Fatal("unbounded shell state")
	}
	for key, c := range b.shell.items {
		c.expires = time.Time{}
		b.shell.items[key] = c
	}
	if _, dirty := b.Snapshot(); dirty || len(b.shell.items) != 0 {
		t.Fatal("expired candidates survived")
	}
}

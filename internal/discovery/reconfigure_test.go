package discovery

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func recoverAt(t *testing.T, cfg api.Config, path string) *Buffer {
	t.Helper()
	b := New(cfg)
	if err := b.Recover(path); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRestartWithMoreSessions(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{true: "legacy", false: "current"}[legacy], func(t *testing.T) {
			path := t.TempDir() + "/state"
			c := api.Config{Node: "a", Namespace: "t", Sessions: map[string]api.Spec{
				"old": {Harness: "pi", NativeID: "n1", Path: "private-file", Readers: []string{"previous-reader"}},
			}}
			b := recoverAt(t, c, path)
			e := api.Observation{Session: "a/old", Harness: "pi", Kind: "open", Trace: strings.Repeat("1", 32), Span: strings.Repeat("2", 16), RecordedAt: 100}
			b.record(e, "n1")
			b.stage(candidate{trace: e.Trace, root: e.Span, span: strings.Repeat("3", 16), start: 1})
			b.Starts(100, 60)
			if err := b.Flush(); err != nil {
				t.Fatal(err)
			}
			if legacy {
				raw, err := json.Marshal([]any{1, c.Node, c.Namespace, api.RegistryScope(), c.Server, c.Servers, "", "", c.AutoPublish, c.Sessions})
				if err != nil {
					t.Fatal(err)
				}
				old := map[string]any{"Scope": api.Digest(raw), "Events": b.events, "Starts": b.starts, "SessionTTLSeconds": 60,
					"Pending": []pendingShell{{Trace: e.Trace, Root: e.Span, Span: strings.Repeat("3", 16), Start: 1, Expires: time.Now().Add(time.Minute)}}}
				data, _ := json.Marshal(old)
				if err = os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			c.Sessions["added"] = api.Spec{Harness: "pi", NativeID: "n2", Path: "other"}
			b = recoverAt(t, c, path)
			if !b.Recovered || len(b.events) != 1 || len(b.shell.items) != 1 || b.Policy() != 60 {
				t.Fatal("adding a source dropped the checkpoint")
			}
			if starts := b.Starts(125, 60); starts["a/old"] != 100 || starts["a/added"] != 125 {
				t.Fatal(starts)
			}
			if err := b.Flush(); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(raw), "private-file") || strings.Contains(string(raw), "previous-reader") {
				t.Fatal("checkpoint disclosed source configuration")
			}
			s := c.Sessions["old"]
			s.Readers = nil
			s.Description = "updated"
			c.Sessions["old"] = s
			if !recoverAt(t, c, path).Recovered {
				t.Fatal("policy update dropped history")
			}
			c.Server = "another-server"
			if recoverAt(t, c, path).Recovered {
				t.Fatal("history crossed registries")
			}
		})
	}
}

func TestSourceRotationOnlyDropsAffectedHistory(t *testing.T) {
	path := t.TempDir() + "/state"
	c := api.Config{Node: "a", Sessions: map[string]api.Spec{
		"keep":   {Harness: "pi", NativeID: "one", Path: "p1"},
		"remove": {Harness: "pi", NativeID: "two", Path: "p2"},
		"rename": {Harness: "pi", NativeID: "three", Path: "p3"},
		"move":   {Harness: "pi", NativeID: "four", Path: "p4"},
	}, AutoPublish: map[string]api.Source{"pi": {Path: "/old"}, "dsh": {Path: "/same"}}}
	b := recoverAt(t, c, path)
	trace := strings.Repeat("1", 32)
	for i, name := range []string{"keep", "remove", "rename", "move", "pi", "dsh"} {
		native := c.Sessions[name].NativeID
		h, id := "pi", "a/"+name
		if native == "" {
			h, native = name, "auto"
			id = "a/otel-" + api.Digest([]byte(h + "\x00" + native))[:32]
		}
		span := strings.Repeat(string(rune('1'+i)), 16)
		b.record(api.Observation{Session: id, Harness: h, Kind: "open", Trace: trace, Span: span, RecordedAt: 100}, native)
		b.stage(candidate{trace: trace, root: span, span: strings.Repeat(string(rune('a'+i)), 16), start: 1})
	}
	b.Starts(100, 60)
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	delete(c.Sessions, "remove")
	c.Sessions["rename"] = api.Spec{Harness: "pi", NativeID: "replacement", Path: "p3"}
	c.Sessions["move"] = api.Spec{Harness: "pi", NativeID: "four", Path: "other"}
	c.AutoPublish["pi"] = api.Source{Path: "/new"}
	c.AutoPublish["dsh"] = api.Source{Path: "/same", Readers: []string{"other"}}
	for i := 0; i < 2; i++ {
		b = recoverAt(t, c, path)
		if len(b.events) != 2 || b.events[0].Session != "a/keep" || b.events[1].Harness != "dsh" || len(b.bindings) != 1 || b.bindings[0].Harness != "dsh" || len(b.shell.items) != 2 {
			t.Fatalf("incorrect retained history: %+v %+v %+v", b.events, b.bindings, b.shell)
		}
		if len(b.starts) != 2 || b.starts["a/keep"] != 100 {
			t.Fatal(b.starts)
		}
		// Re-adding an old source must not resurrect previously pruned events.
		c.Sessions["remove"] = api.Spec{Harness: "pi", NativeID: "two", Path: "p2"}
		c.AutoPublish["pi"] = api.Source{Path: "/old"}
	}
}

func TestStaticExpansionRespectsBindingLimit(t *testing.T) {
	path := t.TempDir() + "/state"
	c := api.Config{Node: "a", AutoPublish: map[string]api.Source{"pi": {Path: "/sessions"}}}
	b := recoverAt(t, c, path)
	for i, native := range []string{"old", "new"} {
		id := "a/otel-" + api.Digest([]byte("pi\x00" + native))[:32]
		b.record(api.Observation{Session: id, Harness: "pi", Kind: "open", Trace: strings.Repeat("1", 32), Span: strings.Repeat(string(rune('1'+i)), 16)}, native)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	c.Sessions = map[string]api.Spec{}
	for i := 0; i < api.MaxNodeSessions-1; i++ {
		c.Sessions[strconv.Itoa(i)] = api.Spec{Harness: "pi"}
	}
	b = recoverAt(t, c, path)
	if len(b.bindings) != 1 || b.bindings[0].NativeID != "new" || len(b.events) != 2 {
		t.Fatal(b.bindings, b.events)
	}
}

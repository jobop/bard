package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestDaemonSwitches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var defaults api.Config
	if !defaults.LoadsUpstream() || !defaults.Publishes() {
		t.Fatal("missing settings must preserve both defaults")
	}
	for _, load := range []bool{false, true} {
		for _, publish := range []bool{false, true} {
			args := []string{fmt.Sprintf("--load-upstream=%t", load), "--publish-sessions", fmt.Sprint(publish)}
			for _, local := range []bool{true, false} {
				if !local {
					args = append(args, "--server", "127.0.0.1:8080", "--listen", "127.0.0.1:0")
				}
				c, standalone, err := daemonOptions(args)
				if err != nil || standalone != local || c.LoadsUpstream() != load || c.Publishes() != publish {
					t.Fatal(args, standalone, err)
				}
			}
		}
	}
}

func TestDaemonSwitchesRequireBooleans(t *testing.T) {
	for _, value := range []string{"", "1", "0", "yes", "FALSE", "null", "pi"} {
		for _, flag := range []string{"--load-upstream", "--publish-sessions"} {
			if _, _, err := daemonOptions([]string{flag + "=" + value}); err == nil {
				t.Fatalf("accepted %s=%s", flag, value)
			}
		}
	}
	file := filepath.Join(t.TempDir(), "daemon.json")
	for _, key := range []string{"loadUpstream", "publishSessions"} {
		for _, raw := range []string{"null", "1", `"false"`} {
			if err := os.WriteFile(file, []byte(fmt.Sprintf(`{"%s":%s}`, key, raw)), 0600); err != nil {
				t.Fatal(err)
			}
			err := serve("daemon", file, "", nil, "skip", nil)
			if err == nil || !(strings.Contains(err.Error(), "bool") || strings.Contains(err.Error(), "true or false")) {
				t.Fatalf("%s=%s: %v", key, raw, err)
			}
		}
	}
}

func TestScopeStartup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		args  []string
		want  string
		local bool
	}{
		{nil, "default", true},
		{[]string{"--scope", "red", "--load-upstream=false"}, "red", true},
		{[]string{"--server", "127.0.0.1:8080"}, "default", false},
		{[]string{"--server", "127.0.0.1:8080", "--scope=blue", "--subscription-mode", "full"}, "blue", false},
	} {
		c, local, err := daemonOptions(tc.args)
		if err != nil || c.Scope != tc.want || local != tc.local {
			t.Fatal(tc, local, c.Scope, err)
		}
	}
	for _, args := range [][]string{{"--scope", "a/b"}, {"--scope="}, {"--scope", "a", "--scope", "b"}, {"--topic", "test"}, {"--topology-scope=topic"}} {
		if _, _, err := daemonOptions(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	for _, mode := range []string{"server", "daemon", "archive"} {
		for raw, want := range map[string]string{`{}`: "default", `{"scope":"blue"}`: "blue", `{"scope":"x","topic":"y"}`: "", `{"Topic":null}`: "", `{"topologyScope":"topic"}`: "", `{"scope":null}`: "", `{"scope":""}`: "", `{"scope":"a/b"}`: ""} {
			var c api.Config
			err := decodeConfig(mode, []byte(raw), &c)
			if (err != nil) != (want == "") || err == nil && c.Scope != want {
				t.Fatal(mode, raw, c.Scope, err)
			}
		}
	}
}

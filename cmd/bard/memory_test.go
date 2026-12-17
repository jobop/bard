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
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	var defaults api.Config
	if !defaults.LoadsUpstream() || !defaults.Publishes() {
		t.Fatal("missing settings must preserve both defaults")
	}
	for _, load := range []bool{false, true} {
		for _, publish := range []bool{false, true} {
			args := []string{fmt.Sprintf("--load-upstream=%t", load), "--publish-sessions", fmt.Sprint(publish)}
			for _, local := range []bool{true, false} {
				if !local {
					args = append(args, "--server", "127.0.0.1:8080", "--store", "127.0.0.1:8081")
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

func TestNamespaceStartup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	for _, tc := range []struct {
		args  []string
		want  string
		local bool
	}{
		{nil, "default", true},
		{[]string{"--namespace", "red", "--load-upstream=false"}, "red", true},
		{[]string{"--server", "127.0.0.1:8080"}, "default", false},
		{[]string{"--server", "127.0.0.1:8080", "--namespace=blue", "--subscription-mode", "full"}, "blue", false},
	} {
		c, local, err := daemonOptions(tc.args)
		if err != nil || c.Namespace != tc.want || local != tc.local {
			t.Fatal(tc, local, c.Namespace, err)
		}
	}
	for _, args := range [][]string{{"--namespace", "a/b"}, {"--namespace="}, {"--namespace", "a", "--namespace", "b"}, {"--namespce", "test"}} {
		if _, _, err := daemonOptions(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	for _, mode := range []string{"server", "daemon", "store"} {
		for raw, want := range map[string]string{
			`{}`: "default", `{"namespace":"blue"}`: "blue",
			`{"namespce":"red"}`: "", `{"namespace":null}`: "",
			`{"namespace":""}`: "", `{"namespace":"a/b"}`: "",
		} {
			var c api.Config
			err := decodeConfig(mode, []byte(raw), &c)
			if (err != nil) != (want == "") || err == nil && c.Namespace != want {
				t.Fatal(mode, raw, c.Namespace, err)
			}
		}
	}
}

func TestRejectObsoleteServiceConfig(t *testing.T) {
	for _, raw := range []string{
		`{"node":"old"}`, `{"advertise":"localhost:9999"}`, `{"archive":"localhost:8888"}`,
		`{"retentionSeconds":60}`, `{"callIdleSeconds":1}`, `{"autoPublish":{"pi":{"autoArchive":true}}}`,
	} {
		var cfg api.Config
		if err := decodeConfig("daemon", []byte(raw), &cfg); err == nil {
			t.Errorf("accepted obsolete configuration %s", raw)
		}
	}
	var cfg api.Config
	if err := decodeConfig("daemon", []byte(`{"publisher":"team","storage":{"type":"http","endpoint":"localhost:8888"}}`), &cfg); err != nil || cfg.Node != "team" || cfg.Storage.Endpoint != "localhost:8888" {
		t.Fatal(cfg, err)
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jobop/bard/internal/harness"
)

func TestLocalAndRemoteDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("BARD_LOCAL_MODE", "")
	for _, key := range []string{"DSH_HOME", "PI_CODING_AGENT_DIR", "XDG_DATA_HOME"} {
		t.Setenv(key, "")
	}
	c, err := localDefaults()
	if err != nil {
		t.Fatal(err)
	}
	for h, rel := range map[string]string{"pi": ".pi/agent/sessions", "dsh": ".dsh/sessions", "opencode": ".local/share/opencode/opencode.db"} {
		s := c.AutoPublish[h]
		if s.Path != filepath.Join(home, rel) || s.Mode != "evidence" || s.Native {
			t.Fatal(h, s)
		}
	}
	remote, err := quick("daemon", []string{"--server", "127.0.0.1:8080"})
	if err != nil || len(remote.AutoPublish) != 0 || remote.Namespace != "default" || remote.Listen != "" {
		t.Fatal(remote, err)
	}
	for mode, listen := range map[string]string{"server": "127.0.0.1:8080", "store": "127.0.0.1:8081"} {
		c, err := quick(mode, nil)
		if err != nil || !c.Auth.None() || c.Listen != listen {
			t.Fatalf("%s default: %+v %v", mode, c, err)
		}
		if _, err := quick(mode, []string{"--auth", "typo"}); err == nil {
			t.Fatalf("%s ignored invalid authentication", mode)
		}
	}
}

func TestAdapterFlagsAreOptIn(t *testing.T) {
	for _, name := range harness.Names() {
		a, _ := harness.Lookup(name)
		path := filepath.Join(t.TempDir(), "sessions")
		c, err := quick("daemon", []string{"--server", "127.0.0.1:8080", "--store", "127.0.0.1:8081", "--" + a.Flag, path})
		if err != nil || len(c.AutoPublish) != 1 || c.AutoPublish[name].Path != path || c.AutoPublish[name].Mode != "" {
			t.Fatalf("%s: unexpected publication namespace %v: %v", name, c.AutoPublish, err)
		}
	}
}

func TestStandaloneDisclosureOverride(t *testing.T) {
	t.Setenv("BARD_LOCAL_MODE", "visible")
	c, err := localDefaults()
	if err != nil || c.AutoPublish["pi"].Mode != "visible" {
		t.Fatal(c, err)
	}
	t.Setenv("BARD_LOCAL_MODE", "native")
	if _, err := localDefaults(); err == nil {
		t.Fatal("unexpected native disclosure")
	}
}

func TestReceiptCarrier(t *testing.T) {
	const valid = "00-0123456789abcdef0123456789abcdef-1234567890abcdef-01"
	if !validCarrier(valid) {
		t.Fatal("rejected W3C traceparent")
	}
	for _, s := range []string{"", valid + "\n", valid + "-extra", "00-0123456789abcdef0123456789abcdef-0000000000000000-01"} {
		if validCarrier(s) {
			t.Fatal("invalid traceparent accepted")
		}
	}
}

func TestRemoteSourceDefaults(t *testing.T) {
	args := []string{"--server", "https://example.org/registry", "--store", "https://example.org/store"}
	for _, tc := range []struct {
		extra []string
		count int
	}{{nil, len(harness.Names())}, {[]string{"--pi-dir", t.TempDir()}, 1}, {[]string{"--publish-sessions=false"}, 0}, {[]string{"--otlp="}, 0}} {
		c, local, err := daemonOptions(append(args, tc.extra...))
		if err != nil || local || len(c.AutoPublish) != tc.count {
			t.Fatal(c, err)
		}
	}
}

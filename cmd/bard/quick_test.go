package main

import (
	"path/filepath"
	"testing"
)

func TestLocalAndRemoteDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range []string{"DSH_HOME", "PI_CODING_AGENT_DIR", "XDG_DATA_HOME"} {
		t.Setenv(key, "")
	}
	c, err := localDefaults()
	if err != nil {
		t.Fatal(err)
	}
	for h, rel := range map[string]string{"pi": ".pi/agent/sessions", "dsh": ".dsh/sessions", "opencode": ".local/share/opencode/opencode.db"} {
		s := c.AutoPublish[h]
		if s.Path != filepath.Join(home, rel) || s.AutoArchive || s.Native {
			t.Fatal(h, s)
		}
	}
	remote, err := quick("daemon", []string{"--server", "127.0.0.1:8080"})
	if err != nil || len(remote.AutoPublish) != 0 || remote.Topic != "default" || remote.Listen != "127.0.0.1:0" {
		t.Fatal(remote, err)
	}
	if _, err := quick("server", []string{"--listen", "127.0.0.1:8080"}); err == nil {
		t.Fatal("implicit cleartext server")
	}
}

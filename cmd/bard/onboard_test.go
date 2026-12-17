package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptAndDoctor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("PATH", home)
	root := filepath.Join(home, "custom-pi")
	t.Setenv("PI_CODING_AGENT_DIR", root)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "extensions", "bard.js")
	var out bytes.Buffer
	run := func(mode, answer string) {
		t.Helper()
		out.Reset()
		if err := setup(mode, []string{"pi"}, strings.NewReader(answer), &out); err != nil {
			t.Fatal(err)
		}
	}
	run("doctor", "")
	run("prompt", "n\n")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("installation without approval")
	}
	run("prompt", "yes\n")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	run("prompt", "")
	if strings.Contains(out.String(), "[y/N]") {
		t.Fatal("unnecessary prompt")
	}
	run("uninstall", "")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("uninstall failed")
	}
}

package main

import (
	"net"
	"os"
	"testing"
)

func TestWebSwitch(t *testing.T) {
	t.Setenv("BARD_WEB_ENABLED", "false")
	os.Unsetenv("BARD_WEB_ENABLED")
	path := t.TempDir() + "/.env"
	if enabled, err := webEnabled(path); err != nil || enabled {
		t.Fatal(enabled, err)
	}
	if err := os.WriteFile(path, []byte("UNRELATED=x\nBARD_WEB_ENABLED='true' # local\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if enabled, err := webEnabled(path); err != nil || !enabled {
		t.Fatal(enabled, err)
	}
	t.Setenv("BARD_WEB_ENABLED", "false")
	if enabled, err := webEnabled(path); err != nil || enabled {
		t.Fatal(enabled, err)
	}
	t.Setenv("BARD_WEB_ENABLED", "typo")
	if _, err := webEnabled(path); err == nil {
		t.Fatal("invalid switch accepted")
	}
}

func TestDaemonLockAndCrashSocket(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := dir + "/a"
	lock, err := lockDaemon(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = lockDaemon(path); err == nil {
		t.Fatal("two owners")
	}
	l, err := listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	if _, err = listen("unix", path); err == nil {
		t.Fatal("took over a live socket")
	}
	l.Close()
	l, err = listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err = os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = listen("unix", path); err == nil {
		t.Fatal("replaced regular file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("file changed")
	}
}

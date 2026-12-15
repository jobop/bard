package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Hold the lock for the process lifetime. Never unlink a socket owned by a
// running daemon, a symlink, or an unrelated regular file.
func lockDaemon(path string) (*os.File, error) {
	if err := privateDir(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot acquire daemon lock: %w", err)
	}
	return f, nil
}

func listen(network, addr string) (net.Listener, error) {
	l, err := net.Listen(network, addr)
	if network != "unix" || !errors.Is(err, syscall.EADDRINUSE) {
		return l, err
	}
	old, e := os.Lstat(addr)
	if e != nil || old.Mode()&os.ModeSocket == 0 || int(old.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return nil, err
	}
	conn, e := net.DialTimeout("unix", addr, time.Second)
	if e == nil {
		conn.Close()
		return nil, err
	}
	if !errors.Is(e, syscall.ECONNREFUSED) {
		return nil, err
	}
	cur, e := os.Lstat(addr)
	if e != nil || !os.SameFile(old, cur) {
		return nil, err
	}
	if e = os.Remove(addr); e != nil {
		return nil, e
	}
	return net.Listen(network, addr)
}

// Only read the opt-in flag. Never execute .env or import its other values.
func webEnabled(path string) (bool, error) {
	const key = "BARD_WEB_ENABLED"
	value, ok := os.LookupEnv(key)
	if !ok {
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			line, _, _ := strings.Cut(scan.Text(), "#")
			k, v, found := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
			if found && strings.TrimSpace(k) == key {
				value = strings.Trim(strings.TrimSpace(v), "'\"")
			}
		}
		if err = scan.Err(); err != nil {
			return false, err
		}
	}
	if value == "" {
		return false, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid %s (use true or false)", key)
	}
	return enabled, nil
}

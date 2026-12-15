package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Called only after binding the private Unix socket. Its path identifies a
// daemon installation, not a credential. A new sandbox gets a fresh label.
func nodeID(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if !api.Name.MatchString(id) {
			return "", fmt.Errorf("invalid node ID in %s", path)
		}
		return id, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	var entropy [16]byte
	if _, err = rand.Read(entropy[:]); err != nil {
		return "", err
	}
	id := "n-" + hex.EncodeToString(entropy[:])
	f, err := os.CreateTemp(filepath.Dir(path), ".node-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(id + "\n")
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	return id, os.Rename(f.Name(), path)
}

func quick(mode string, args []string) (api.Config, error) {
	var c api.Config
	f := flag.NewFlagSet(mode, flag.ContinueOnError)
	f.StringVar(&c.Auth.Mode, "auth", "", "none for trusted networks")
	f.StringVar(&c.Topic, "topic", "default", "collaboration topic")
	switch mode {
	case "server":
		f.StringVar(&c.Listen, "listen", "127.0.0.1:8080", "HTTP address")
		f.StringVar(&c.Archive, "archive", "", "archive address for this topic")
		f.StringVar(&c.Catalog, "catalog", "", "archive catalog file")
	case "archive":
		f.StringVar(&c.Listen, "listen", "127.0.0.1:8081", "HTTP address")
		c.Storage.Type = "memory"
	case "daemon":
		f.StringVar(&c.Server, "server", "", "registry host:port (trusted network only)")
		f.StringVar(&c.Node, "node", "", "optional stable node ID")
		f.StringVar(&c.Listen, "listen", "", "local host:port")
		f.StringVar(&c.Advertise, "advertise", "", "peer-facing host:port")
		f.StringVar(&c.Archive, "archive", "", "archive address")
		f.StringVar(&c.OTLPListen, "otlp", "127.0.0.1:4318", "loopback OTLP address")
		f.IntVar(&c.SyncSeconds, "sync", 2, "directory refresh interval in seconds")
	}
	paths := map[string]*string{}
	if mode == "daemon" {
		for h, name := range map[string]string{"pi": "pi-dir", "dsh": "dsh-dir", "opencode": "opencode-db"} {
			paths[h] = f.String(name, "", "explicitly share visible text from "+h)
		}
	}
	if err := f.Parse(args); err != nil {
		return c, err
	}
	if f.NArg() != 0 {
		return c, fmt.Errorf("unexpected startup arguments")
	}
	if mode == "daemon" && c.Auth.Mode == "" {
		c.Auth.Mode = "none"
	}
	if !c.Auth.None() {
		return c, fmt.Errorf("startup flags require --auth none; use a config file for mTLS")
	}
	if mode == "server" && c.Archive != "" {
		c.Archives = map[string]string{c.Topic: c.Archive}
	}
	if mode == "daemon" {
		if c.Server == "" {
			return c, fmt.Errorf("--server host:port required")
		}
		if c.Listen == "" {
			// UDP connect only selects the interface. No packet is sent.
			conn, err := net.DialTimeout("udp", c.Server, 3*time.Second)
			if err != nil {
				return c, fmt.Errorf("cannot select local interface; specify --listen: %w", err)
			}
			host, _, err := net.SplitHostPort(conn.LocalAddr().String())
			conn.Close()
			if err != nil {
				return c, err
			}
			c.Listen = net.JoinHostPort(host, "0")
		}
		c.AutoPublish = map[string]api.Source{}
		for h, p := range paths {
			if *p != "" {
				abs, err := filepath.Abs(*p)
				if err != nil {
					return c, err
				}
				c.AutoPublish[h] = api.Source{Path: abs}
			}
		}
	}
	return c, nil
}

// Local discovery only binds sessions observed through an installed plugin.
func localDefaults() (api.Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return api.Config{}, err
	}
	root := func(key, fallback string) string {
		if dir := os.Getenv(key); filepath.IsAbs(dir) {
			return dir
		}
		return filepath.Join(home, fallback)
	}
	return api.Config{Auth: api.Auth{Mode: "none"}, Topic: "default", Server: "localhost:0", Advertise: "localhost:0",
		OTLPListen: "127.0.0.1:19438", SyncSeconds: 1, AutoPublish: map[string]api.Source{
			"dsh":      {Path: filepath.Join(root("DSH_HOME", ".dsh"), "sessions")},
			"pi":       {Path: filepath.Join(root("PI_CODING_AGENT_DIR", ".pi/agent"), "sessions")},
			"opencode": {Path: filepath.Join(root("XDG_DATA_HOME", ".local/share"), "opencode", "opencode.db")},
		}}, nil
}

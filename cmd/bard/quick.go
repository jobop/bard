package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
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
	var store string
	f := flag.NewFlagSet(mode, flag.ContinueOnError)
	f.StringVar(&c.Auth.Mode, "auth", "", "none for trusted networks")
	f.StringVar(&c.Namespace, "namespace", api.DefaultNamespace, "collaboration namespace")
	if mode == "server" || mode == "daemon" {
		f.StringVar(&store, "store", "", "Session Store host:port (server may use s3)")
	}
	switch mode {
	case "server":
		f.StringVar(&c.Listen, "listen", "127.0.0.1:8080", "HTTP address")
		f.StringVar(&c.Catalog, "catalog", "", "archive catalog file")
	case "store":
		f.StringVar(&c.Listen, "listen", "127.0.0.1:8081", "HTTP address")
		f.StringVar(&c.Storage.Type, "storage", "memory", "memory or file")
		f.StringVar(&c.Storage.Path, "path", "", "private directory for file storage")
	case "daemon":
		f.StringVar(&c.SubscriptionMode, "subscription-mode", "", "directory subscription: related (default) or full")
		f.StringVar(&c.Server, "server", "", "registry host:port (trusted network only)")
		f.StringVar(&c.Node, "publisher", "", "stable publishing identity")
		f.StringVar(&c.OTLPListen, "otlp", "127.0.0.1:4318", "loopback OTLP address")
		f.IntVar(&c.SyncSeconds, "sync", 2, "directory refresh interval in seconds")
	}
	paths := map[string]*string{}
	if mode == "daemon" {
		for _, h := range harness.Names() {
			a, _ := harness.Lookup(h)
			name := a.Flag
			paths[h] = f.String(name, "", "explicitly share visible text from "+h)
		}
	}
	if err := f.Parse(args); err != nil {
		return c, err
	}
	if !api.Name.MatchString(c.Namespace) {
		return c, fmt.Errorf("invalid namespace name")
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
	if mode == "server" && store != "" {
		c.Archives = map[string]string{c.Namespace: store}
	}
	if mode == "daemon" {
		if c.Server == "" {
			return c, fmt.Errorf("--server host:port required")
		}
		if store != "" {
			c.Storage = api.Storage{Type: "http", Endpoint: store}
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
	mode := os.Getenv("BARD_LOCAL_MODE")
	if mode == "" {
		mode = "evidence"
	}
	if mode != "visible" && mode != "evidence" {
		return api.Config{}, fmt.Errorf("BARD_LOCAL_MODE must be visible or evidence")
	}
	sources := map[string]api.Source{}
	for _, name := range harness.Names() {
		a, _ := harness.Lookup(name)
		sources[name] = api.Source{Mode: mode, Path: a.Source.Resolve(home)}
	}
	return api.Config{Auth: api.Auth{Mode: "none"}, Namespace: api.DefaultNamespace, Server: "localhost:0",
		OTLPListen: "127.0.0.1:19438", SyncSeconds: 1, AutoPublish: sources}, nil
}

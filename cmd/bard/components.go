package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/jobop/bard/internal/api"
	"gopkg.in/yaml.v3"
)

const allComponents = "registry: {}\nstore: {}\nweb: {}"

// Each YAML section is an independent listener. Reuse the JSON decoder for
// the existing field names, namespace defaults and unknown-key checks.
func components(raw []byte) (map[string]api.Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var parts map[string]map[string]any
	if err := dec.Decode(&parts); err != nil {
		return nil, err
	}
	if len(parts) == 0 || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one YAML document with registry, web or store")
	}
	options := map[string][]string{
		"registry": {"mysql", "catalog", "archives", "topologyFilters", "callTTLSeconds", "sessionTTLSeconds", "maxSessionUploadBytes", "maxArchivedSessions", "maxArchiveEvidence"},
		"web":      {"server", "publisher"},
		"store":    {"auth", "storage", "mysql", "redis"},
	}
	configs := map[string]api.Config{}
	for name, fields := range parts {
		if _, ok := options[name]; !ok {
			return nil, fmt.Errorf("unknown component %q", name)
		}
		if fields == nil {
			return nil, fmt.Errorf("empty %s configuration", name)
		}
		for key := range fields {
			switch key {
			case "listen", "namespace":
			default:
				if !slices.Contains(options[name], key) {
					return nil, fmt.Errorf("unsupported %s field %q", name, key)
				}
			}
		}
		data, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		var c api.Config
		if err := decodeConfig(name, data, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if _, present := fields["mysql"]; present && c.MySQL == nil {
			return nil, fmt.Errorf("%s.mysql requires a database configuration", name)
		}
		if _, present := fields["redis"]; present && (c.Redis == nil || c.Redis.Address == "" || c.MySQL != nil || c.Storage.Type != "s3") {
			return nil, errors.New("store.redis requires address and S3 storage without store.mysql")
		}
		if name == "store" && c.MySQL != nil && c.Storage.Type != "s3" {
			return nil, errors.New("store.mysql requires storage.type: s3")
		}
		if name == "registry" && c.MySQL == nil {
			if _, ok := fields["catalog"]; !ok {
				c.Catalog = "./catalog.json"
			}
		}
		if name == "store" {
			if _, ok := fields["storage"]; !ok {
				c.Storage = api.Storage{Type: "file", Path: "./sessions"}
			}
		}
		if name == "web" {
			if c.Server == "" {
				c.Server = "127.0.0.1:8080"
				if reg := parts["registry"]; reg != nil {
					if addr, ok := reg["listen"].(string); ok && addr != "" {
						c.Server = addr
					}
					if _, specified := fields["namespace"]; !specified {
						if ns, ok := reg["namespace"].(string); ok {
							c.Namespace = ns
						}
					}
				}
			}
			if c.Node == "" {
				c.Node = "web"
			}
		}
		configs[name] = c
	}
	return configs, nil
}

func serveComponents(raw []byte) error {
	configs, err := components(raw)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, len(configs))
	for mode, c := range configs {
		go func() {
			err := serveConfig(ctx, mode, c, "", "", nil, false)
			if err != nil {
				err = fmt.Errorf("%s: %w", mode, err)
			}
			done <- err
		}()
	}
	var result error
	for range configs {
		if err := <-done; err != nil && result == nil {
			result = err
			stop()
		}
	}
	return result
}

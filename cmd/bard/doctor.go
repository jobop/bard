package main

import (
	"fmt"
	"net"
	"net/http"
	"os"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
	"github.com/jobop/bard/internal/daemon"
	"github.com/jobop/bard/internal/server"
)

// Run against private temporary data, independent of the user's running services.
func selfTest() error {
	dir, err := os.MkdirTemp("", "bard-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	reg, err := server.New(api.Config{})
	if err != nil {
		return err
	}
	defer reg.Close()
	store, err := archive.Open(api.Storage{Type: "memory"})
	if err != nil {
		return err
	}
	start := func(h http.Handler) (string, func(), error) {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			return "", nil, e
		}
		srv := api.HTTP(h)
		go srv.Serve(l)
		return "http://" + l.Addr().String(), func() { srv.Close() }, nil
	}
	registry, stop, err := start(reg)
	if err != nil {
		return err
	}
	defer stop()
	endpoint, stopStore, err := start(archive.Service{Namespace: api.DefaultNamespace, Store: store})
	if err != nil {
		return err
	}
	defer stopStore()
	if err = daemon.CheckHandoff(registry, endpoint, dir); err != nil {
		return fmt.Errorf("isolated handoff: %w", err)
	}
	fmt.Println("Isolated test passed: registry, publication, upstream discovery and byte-for-byte Store retrieval. No live services or models tested.")
	return nil
}

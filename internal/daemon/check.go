package daemon

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
)

// CheckHandoff exercises the normal publication and read paths without starting background loops.
func CheckHandoff(registry, store, dir string) error {
	cfg := api.Config{Node: "source", Namespace: api.DefaultNamespace, Server: registry, Storage: api.Storage{Type: "http", Endpoint: store}}
	a, err := New(cfg)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := New(api.Config{Node: "reader", Namespace: cfg.Namespace, Server: registry, CacheDir: dir})
	if err != nil {
		return err
	}
	defer b.Close()
	a.syncGraph()
	request := discovery.Lifecycle{Op: "open", Harness: "x-check", Alias: "task"}
	root, err := a.Discovery.Lifecycle(request)
	if err != nil {
		return err
	}
	body := []byte(`{"status":"ready"}`)
	_, err = a.Publish(context.Background(), Session{ID: root.Session, Data: body, Meta: api.Meta{Harness: request.Harness, Format: "session-json", Revision: 1}})
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	request.Op, request.Headers = "dispatch", root.Headers
	job, err := a.Discovery.Lifecycle(request)
	if err != nil {
		return err
	}
	request.Op, request.Headers = "open", job.Headers
	active, err := b.Discovery.Lifecycle(request)
	if err != nil {
		return err
	}
	for _, d := range []*Daemon{a, b} {
		events, _ := d.Discovery.Snapshot()
		if err = d.register(new(atomic.Int64), &api.Registration{Stamp: time.Now().UnixMicro(), Sessions: map[string]api.Meta{}, Observations: events}); err != nil {
			return err
		}
	}
	b.syncGraph()
	result, err := b.dispatch(api.Query{Op: "fetch", Invocation: active.Invocation, Session: root.Session})
	if err != nil {
		return fmt.Errorf("recall: %w", err)
	}
	file, ok := result.(File)
	if !ok {
		return fmt.Errorf("missing recalled file")
	}
	data, err := os.ReadFile(file.Path)
	if err != nil {
		return err
	}
	if !bytes.Equal(body, data) {
		return fmt.Errorf("session data mismatch")
	}
	return nil
}

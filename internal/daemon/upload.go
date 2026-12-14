package daemon

import (
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"github.com/jobop/bard/internal/provider"
	"strings"
	"time"
)

func (d *Daemon) upload(id string) (api.Publication, error) {
	d.uploadMu.Lock()
	defer d.uploadMu.Unlock()
	c := d.lib.cfg
	var pub api.Publication
	if c.Archive == "" {
		return pub, fmt.Errorf("archive not configured")
	}
	owner, alias, _ := strings.Cut(id, "/")
	spec, ok := c.Sessions[alias]
	if !api.ValidID(id) || owner != c.Node || !ok {
		return pub, fmt.Errorf("unknown local snapshot")
	}
	// Read the file at upload time so a final append is not lost between polls.
	rows, err := provider.Load(spec)
	if err != nil {
		return pub, err
	}
	meta := api.Meta{Provider: spec.Provider, Readers: spec.Readers, Version: api.Hash(rows), Count: len(rows)}
	doc := api.Snapshot{Session: id, Meta: meta, Records: rows}
	cl := identity.Client(d.tls, "archive."+c.Topic)
	defer cl.CloseIdleConnections()
	cl.Timeout = 90 * time.Second
	var version string
	if err := api.Call(cl, "https://"+c.Archive+"/v1/snapshots", doc, &version); err != nil {
		return pub, err
	}
	if version != meta.Version {
		return pub, fmt.Errorf("unconfirmed snapshot")
	}
	pub = api.Publication{Session: id, Meta: meta}
	pub.Meta.Retrieval = "http"
	pub.Meta.Address = c.Archive
	var success bool
	if err := api.Call(d.control, "https://"+c.Server+"/publish", pub, &success); err != nil || !success {
		return pub, fmt.Errorf("snapshot stored but registration failed, retry upload: %v", err)
	}
	return pub, nil
}

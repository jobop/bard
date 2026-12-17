package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
	"github.com/jobop/bard/internal/provider"
)

func (d *Daemon) upload(id string) (api.Publication, error) {
	d.uploadMu.Lock()
	defer d.uploadMu.Unlock()
	return d.uploadLocked(context.Background(), id, "")
}
func (d *Daemon) prepareUpload(id string) ([]byte, api.Meta, error) {
	c := d.lib.cfg
	var meta api.Meta
	if !c.Publishes() {
		return nil, meta, api.ErrPublishDisabled
	}
	if c.Archive == "" {
		return nil, meta, fmt.Errorf("archive not configured")
	}
	owner, alias, _ := strings.Cut(id, "/")
	spec, ok := c.Sessions[alias]
	if !api.ValidID(id) || owner != c.Node {
		return nil, meta, fmt.Errorf("unknown local snapshot")
	}
	// Read the file at upload time so a final append is not lost between polls.
	var data []byte
	var err error
	if ok {
		data, meta, err = provider.File(spec)
	} else {
		item, e := d.lib.read(owner, api.Query{Session: id})
		if e != nil || item.auto == nil {
			return nil, meta, fmt.Errorf("unknown local snapshot")
		}
		data, meta, err = item.auto.read()
	}
	if err != nil {
		return nil, meta, err
	}
	d.lib.RLock()
	meta = d.lib.stamp(id, meta)
	d.lib.RUnlock()
	if meta.Expired(time.Now().Unix()) {
		return nil, meta, fmt.Errorf("session expired")
	}
	meta, err = d.reports.Apply(id, meta)
	if err != nil {
		return nil, meta, err
	}
	return data, meta, nil
}

func (d *Daemon) uploadLocked(ctx context.Context, id, confirmed string) (api.Publication, error) {
	c := d.lib.cfg
	var pub api.Publication
	data, meta, err := d.prepareUpload(id)
	if err != nil {
		return pub, err
	}
	// Measure exactly the bytes that would be sent, after decompression or filtering.
	graph, err := d.topology()
	if err != nil || graph.Stale || graph.MaxSessionUploadBytes < 1 || graph.MaxSessionUploadBytes > api.MaxFile {
		return pub, fmt.Errorf("upload policy unavailable or stale; wait for server synchronization")
	}
	if len(data) > graph.MaxSessionUploadBytes {
		return pub, fmt.Errorf("session %s is %d bytes, exceeding the server upload limit of %d bytes", id, len(data), graph.MaxSessionUploadBytes)
	}
	if graph.RetentionSeconds > 0 {
		if meta.StartedAt <= 0 {
			return pub, fmt.Errorf("session not registered")
		}
		meta.ExpiresAt = meta.StartedAt + graph.RetentionSeconds
		if meta.Expired(time.Now().Unix()) {
			return pub, fmt.Errorf("session expired")
		}
	}
	if confirmed != meta.Version {
		if err := d.storeSnapshot(ctx, id, meta, data); err != nil {
			return pub, err
		}
	}
	pub = api.Publication{Session: id, Meta: meta}
	pub.Meta.Retrieval = d.archiveMethod()
	pub.Meta.Address = c.Archive
	if d.Discovery != nil {
		pub.Evidence = d.Discovery.Evidence(id)
	}
	var success bool
	if err := d.registry("/publish", pub, &success); err != nil || !success {
		return pub, fmt.Errorf("snapshot stored but registration failed, retry upload: %v", err)
	}
	pub.Evidence = nil
	return pub, nil
}

func (d *Daemon) storeSnapshot(parent context.Context, id string, meta api.Meta, data []byte) error {
	c := d.lib.cfg
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	if d.objects != nil {
		return d.objects.Save(ctx, c.Node, id, meta, data)
	}
	cl := identity.ClientFor(c, d.tls, "archive."+c.Namespace)
	defer cl.CloseIdleConnections()
	cl.Timeout = 0 // The request context carries the longer upload deadline.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.Auth.Scheme()+c.Archive+api.Files+id, bytes.NewReader(data))
	if err != nil {
		return err
	}
	header, _ := json.Marshal(meta)
	req.Header.Set("Bard-Meta", string(header))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("upload failed: %s", resp.Status)
	}
	var version string
	if json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&version) != nil || version != meta.Version {
		return fmt.Errorf("unconfirmed snapshot")
	}
	return nil
}

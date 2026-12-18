package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/provider"
)

// The same lock covers SDK, automatic and explicit publication of an ID.
// Bound lock memory independently of the number of historical sessions.
func (d *Daemon) uploadLock(id string) *sync.Mutex {
	key := sha256.Sum256([]byte(id))
	return &d.uploadLocks[int(key[0])%len(d.uploadLocks)]
}

func (d *Daemon) upload(id string) (api.Publication, error) {
	lock := d.uploadLock(id)
	lock.Lock()
	defer lock.Unlock()
	return d.uploadLocked(context.Background(), id, "")
}
func (d *Daemon) prepareUpload(id string) ([]byte, api.Meta, error) {
	c := d.lib.cfg
	var meta api.Meta
	if !c.Publishes() {
		return nil, meta, api.ErrPublishDisabled
	}
	if c.StoreAddress == "" {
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
	path := spec.Path
	var auto *automatic
	if !ok {
		item, e := d.lib.read(owner, api.Query{Session: id})
		if e != nil || item.auto == nil {
			return nil, meta, fmt.Errorf("unknown local snapshot")
		}
		auto = item.auto
		path = auto.path
	}
	// Read the source clock before and after extraction. Never associate
	// old bytes with a newer revision, including SQLite WAL-only changes.
	revision := func() (int64, error) {
		info, e := os.Stat(path)
		if e != nil {
			return 0, e
		}
		at := info.ModTime().UnixMicro()
		if auto != nil {
			if h, yes := auto.source.Adapter(auto.binding.Harness); yes {
				if file := h.Store.Sidecar(path); file != "" {
					if wal, e := os.Stat(file); e == nil {
						at = max(at, wal.ModTime().UnixMicro())
					}
				}
			}
		}
		return at, nil
	}
	before, err := revision()
	if err != nil {
		return nil, meta, err
	}
	if ok {
		data, meta, err = provider.File(spec)
	} else {
		data, meta, err = auto.read()
	}
	if err != nil {
		return nil, meta, err
	}
	after, err := revision()
	if err != nil || before != after {
		return nil, meta, fmt.Errorf("source changed during publication, retry")
	}
	meta.Revision = after
	d.lib.RLock()
	meta = d.lib.stamp(id, meta)
	d.lib.RUnlock()
	if meta.Expired(time.Now().Unix()) {
		return nil, meta, fmt.Errorf("session expired")
	}
	return data, meta, nil
}

func (d *Daemon) uploadLocked(ctx context.Context, id, confirmed string) (api.Publication, error) {
	data, meta, err := d.prepareUpload(id)
	if err != nil {
		return api.Publication{}, err
	}
	return d.publish(ctx, Session{ID: id, Data: data, Meta: meta}, confirmed)
}

// Publish is the single publication path for native sources and SDK producers.
func (d *Daemon) Publish(ctx context.Context, input Session) (api.Publication, error) {
	lock := d.uploadLock(input.ID)
	lock.Lock()
	defer lock.Unlock()
	return d.publish(ctx, input, "")
}

func (d *Daemon) publish(ctx context.Context, input Session, confirmed string) (api.Publication, error) {
	var pub api.Publication
	c := d.lib.cfg
	id, data, meta := input.ID, input.Data, input.Meta
	if !c.Publishes() {
		return pub, api.ErrPublishDisabled
	}
	if c.StoreAddress == "" || !api.ValidID(id) || !strings.HasPrefix(id, c.Node+"/") {
		return pub, fmt.Errorf("expected own session and configured Session Store")
	}
	if meta.Provider == "" {
		meta.Provider = meta.Harness
	}
	if meta.Format == "" {
		meta.Format = "visible-json"
	}
	if meta.Count == 0 {
		meta.Count = 1
	}
	if meta.StartedAt == 0 {
		meta.StartedAt = time.Now().Unix()
	}
	meta.Version = api.Digest(data)
	meta.Size = len(data)
	meta.Readable = false
	meta.Retrieval = ""
	meta.Address = ""
	if len(data) == 0 || !meta.Valid() || meta.Revision < 0 || c.StoreAuth().None() && len(meta.Readers) > 0 {
		return pub, fmt.Errorf("invalid session metadata or empty body")
	}
	meta, err := d.reportMeta(id, meta)
	if err != nil {
		return pub, err
	}
	// Measure exactly the bytes that would be sent, after decompression or filtering.
	graph, err := d.topology()
	if err != nil || graph.Stale ||
		graph.SessionTTLSeconds < 1 || graph.SessionTTLSeconds > 31536000 ||
		graph.MaxSessionUploadBytes < 1 || graph.MaxSessionUploadBytes > api.MaxFile {
		return pub, fmt.Errorf("upload policy unavailable or stale; wait for server synchronization")
	}
	if len(data) > graph.MaxSessionUploadBytes {
		return pub, fmt.Errorf("session %s is %d bytes, exceeding the server upload limit of %d bytes", id, len(data), graph.MaxSessionUploadBytes)
	}
	meta.ExpiresAt = meta.StartedAt + graph.SessionTTLSeconds
	if meta.Expired(time.Now().Unix()) {
		return pub, fmt.Errorf("session expired")
	}
	if confirmed != meta.Version {
		receipt, err := d.storeSnapshot(ctx, id, meta, data)
		if err != nil {
			return pub, err
		}
		if receipt.Version != meta.Version || receipt.Revision != meta.Revision ||
			receipt.StartedAt <= 0 || receipt.StartedAt > meta.StartedAt ||
			receipt.ExpiresAt <= time.Now().Unix() || receipt.ExpiresAt <= receipt.StartedAt {
			return pub, fmt.Errorf("invalid or expired store receipt")
		}
		// A previous attempt may have succeeded before directory registration.
		// An older snapshot must never inherit a longer retention policy.
		meta.StartedAt = receipt.StartedAt
		meta.ExpiresAt = min(receipt.ExpiresAt, receipt.StartedAt+graph.SessionTTLSeconds)
		if meta.Expired(time.Now().Unix()) {
			return pub, fmt.Errorf("session expired")
		}
	}
	pub = api.Publication{Session: id, Meta: meta}
	pub.Meta.Retrieval = d.archiveMethod()
	pub.Meta.Address = c.StoreAddress
	if pub.Meta.Retrieval == "http" {
		pub.Meta.Address = c.StoreURL()
	}
	if d.Discovery != nil {
		pub.Evidence = d.Discovery.Evidence(id)
	}
	var success bool
	if err := d.registry("/publish", pub, &success); err != nil || !success {
		return pub, fmt.Errorf("snapshot stored but registration failed, retry upload: %v", err)
	}
	// Mirror independently durable metadata during a database partition.
	if graph.Degraded && len(c.Servers) > 1 {
		for i, addr := range c.Servers {
			if uint32(i) == d.preferred.Load() {
				continue
			}
			cl := *d.control
			cl.Timeout = 2 * time.Second
			var ok bool
			_ = api.Call(&cl, c.Auth.RegistryURL(addr)+"/publish", pub, &ok)
		}
	}
	pub.Evidence = nil
	return pub, nil
}

func (d *Daemon) storeSnapshot(parent context.Context, id string, meta api.Meta, data []byte) (api.StoreReceipt, error) {
	var receipt api.StoreReceipt
	c := d.lib.cfg
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	if d.objects != nil {
		return d.objects.Save(ctx, c.Node, id, meta, data)
	}
	cl := *d.storeClient
	cl.Timeout = 0 // The request context carries the longer upload deadline.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.StoreURL()+api.Files+id, bytes.NewReader(data))
	if err != nil {
		return receipt, err
	}
	header, _ := json.Marshal(meta)
	req.Header.Set("Bard-Meta", string(header))
	// Do not rotate away a directory-confirmed body using a stale local view.
	g, err := d.registryView(id, false)
	if err != nil {
		return receipt, err
	}
	base := g.Sessions[id]
	if base.Retrieval == "http" {
		req.Header.Set("Bard-Base-Version", base.Version)
		req.Header.Set("Bard-Base-Revision", strconv.FormatInt(base.Revision, 10))
	} else {
		req.Header.Set("Bard-Base-Version", "")
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := cl.Do(req)
	if err != nil {
		return receipt, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return receipt, fmt.Errorf("upload failed: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 513))
	if err != nil || len(raw) > 512 || json.Unmarshal(raw, &receipt) != nil {
		return receipt, fmt.Errorf("unconfirmed snapshot")
	}
	return receipt, nil
}

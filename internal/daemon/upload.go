package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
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
	return d.uploadLocked(context.Background(), id, api.StoreReceipt{}, nil)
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

func (d *Daemon) uploadLocked(ctx context.Context, id string, confirmed api.StoreReceipt, evidence []api.Observation) (api.Publication, error) {
	data, meta, err := d.prepareUpload(id)
	if err != nil {
		return api.Publication{}, err
	}
	return d.publish(ctx, Session{ID: id, Data: data, Meta: meta}, confirmed, evidence)
}

// Publish is the single publication path for native sources and SDK producers.
func (d *Daemon) Publish(ctx context.Context, input Session) (api.Publication, error) {
	lock := d.uploadLock(input.ID)
	lock.Lock()
	defer lock.Unlock()
	return d.publish(ctx, input, api.StoreReceipt{}, nil)
}

func (d *Daemon) publish(ctx context.Context, input Session, confirmed api.StoreReceipt, evidence []api.Observation) (api.Publication, error) {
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
		return pub, &api.HTTPError{Status: 413, Message: fmt.Sprintf("session %s (%s) is %d bytes, exceeding the server upload limit of %d bytes", id, meta.Format, len(data), graph.MaxSessionUploadBytes)}
	}
	meta.ExpiresAt = meta.StartedAt + graph.SessionTTLSeconds
	if meta.Expired(time.Now().Unix()) {
		return pub, fmt.Errorf("session expired")
	}
	if evidence == nil && d.Discovery != nil {
		evidence = d.Discovery.Evidence(id)
	}
	if old, ok := d.pending.Load(id); ok {
		confirmed, err = d.retryRegistration(id, old.(api.Meta), meta, evidence, graph.Degraded)
		if err != nil {
			return pub, err
		}
	}

	// An evidence-only update must not advance the revision or renew the lease.
	receipt := confirmed
	write := receipt.Version != meta.Version || receipt.ExpiresAt <= time.Now().Unix()
	if write {
		receipt, err = d.storeSnapshot(ctx, id, meta, data)
		if err != nil {
			return pub, err
		}
		if receipt.Version != meta.Version || receipt.Revision != meta.Revision ||
			receipt.StartedAt <= 0 || receipt.StartedAt > meta.StartedAt ||
			receipt.ExpiresAt <= time.Now().Unix() || receipt.ExpiresAt <= receipt.StartedAt {
			return pub, fmt.Errorf("invalid or expired store receipt")
		}
	}
	meta.Revision, meta.StartedAt = receipt.Revision, receipt.StartedAt
	meta.ExpiresAt = min(receipt.ExpiresAt, receipt.StartedAt+graph.SessionTTLSeconds)
	if meta.Expired(time.Now().Unix()) {
		return pub, fmt.Errorf("session expired")
	}
	meta.Retrieval, meta.Address = d.archiveMethod(), c.StoreAddress
	if meta.Retrieval == "http" {
		meta.Address = c.StoreURL()
	}
	pub = api.Publication{Session: id, Meta: meta, Evidence: evidence}
	if write {
		d.setPending(id, meta)
	}
	err = d.registerPublication(pub, graph.Degraded)
	pub.Evidence = nil
	return pub, err
}

// Keep one receipt and its publication metadata until /publish succeeds.
// Evidence is already checkpointed independently by discovery.
func (d *Daemon) setPending(id string, m api.Meta) {
	idx := d.lib.sourceDB
	var err error
	if m.Version == "" {
		if _, ok := d.pending.LoadAndDelete(id); ok && idx != nil {
			_, err = idx.db.Exec("DELETE FROM pending WHERE id=?", id)
		}
	} else {
		d.pending.Store(id, m)
		if idx != nil {
			raw, _ := json.Marshal(m)
			_, err = idx.db.Exec("INSERT OR REPLACE INTO pending VALUES(?,?,?,?)", id, idx.scope, m.ExpiresAt, raw)
		}
	}
	if err != nil {
		log.Printf("archive checkpoint %s: %v", id, err)
	}
}

// Complete the previous registration before choosing a CAS base for new bytes.
func (d *Daemon) retryRegistration(id string, m, next api.Meta, evidence []api.Observation, degraded bool) (api.StoreReceipt, error) {
	var empty api.StoreReceipt
	if m.Expired(time.Now().Unix()) {
		d.setPending(id, api.Meta{})
		return empty, nil
	}
	if m.Version == next.Version && m.Revision == next.Revision {
		// Let the Store validate SDK metadata and any reader change.
		if m.Format != "session-json" && slices.Equal(m.Readers, next.Readers) {
			return m.StoreReceipt(), nil
		}
		return empty, nil
	}
	g, err := d.registryView(id, false)
	if err != nil {
		return empty, err
	}
	if current := g.Sessions[id]; current.Retrieval == m.Retrieval && current.Revision >= m.Revision {
		d.setPending(id, api.Meta{})
		return empty, nil
	}
	// A pending revision cannot grant new access or restore a revoked grant.
	m.Readers = slices.DeleteFunc(slices.Clone(next.Readers), func(reader string) bool {
		return !slices.Contains(m.Readers, reader)
	})
	if len(m.Readers) == 0 && !d.lib.cfg.StoreAuth().None() {
		m.Readers = []string{d.lib.cfg.Node}
	}
	return empty, d.registerPublication(api.Publication{Session: id, Meta: m, Evidence: evidence}, degraded)
}

func (d *Daemon) registerPublication(pub api.Publication, degraded bool) error {
	c := d.lib.cfg
	var success bool
	if err := d.registry("/publish", pub, &success); err != nil || !success {
		return fmt.Errorf("snapshot stored but registration failed, retry upload: %v", err)
	}
	// Mirror independently durable metadata during a database partition.
	if degraded && len(c.Servers) > 1 {
		for i, addr := range c.Servers {
			if uint32(i) == d.preferred.Load() {
				continue
			}
			cl := *d.control
			cl.Timeout = 2 * time.Second
			var ok bool
			_ = api.Call(&cl, api.RegistryURL(addr)+"/publish", pub, &ok)
		}
	}
	d.setPending(pub.Session, api.Meta{})
	return nil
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
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		msg := fmt.Sprintf("Store rejected %s snapshot of %d bytes (HTTP 413)", meta.Format, len(data))
		if limit, _ := strconv.Atoi(resp.Header.Get("Bard-Max-Bytes")); limit > 0 {
			msg += fmt.Sprintf(", limit of %d bytes", limit)
		}
		return receipt, &api.HTTPError{Status: resp.StatusCode, Message: msg}
	}
	if resp.StatusCode != 200 {
		return receipt, fmt.Errorf("upload failed: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 513))
	if err != nil || len(raw) > 512 || json.Unmarshal(raw, &receipt) != nil {
		return receipt, fmt.Errorf("unconfirmed snapshot")
	}
	return receipt, nil
}

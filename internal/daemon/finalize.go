package daemon

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
)

type confirmation struct {
	Session      string   `json:"session"`
	Version      string   `json:"version"`
	Calls        []string `json:"calls,omitempty"`
	SnapshotOnly bool     `json:"snapshot_only"`
	Confirmed    bool     `json:"confirmed"`
}

// The orchestrator must stop writers and flush the harness before finalizing.
// Pin the required invocations so an eviction cannot weaken a pending check.
func (d *Daemon) finalize(parent context.Context, q api.Query) (confirmation, error) {
	var result confirmation
	cfg := d.lib.cfg
	if !cfg.Publishes() {
		return result, api.ErrPublishDisabled
	}
	if cfg.StoreAddress == "" || !api.ValidID(q.Session) || !strings.HasPrefix(q.Session, cfg.Node+"/") {
		return result, fmt.Errorf("expected a local session and configured archive")
	}
	if len(q.Calls) > api.MaxObservations || q.SnapshotOnly != (len(q.Calls) == 0) {
		return result, fmt.Errorf("specify required calls or snapshot-only")
	}
	for _, k := range q.Calls {
		if !api.ValidCall(k) {
			return result, fmt.Errorf("invalid invocation")
		}
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	check := api.ArchiveCheck{Session: q.Session, SnapshotOnly: q.SnapshotOnly, Calls: map[string]api.Invocation{}}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		d.syncGraph()
		g, err := d.localCalls()
		if err != nil || g.Stale {
			return result, fmt.Errorf("archive policy unavailable or stale")
		}
		ready := true
		for _, k := range q.Calls {
			c, ok := g.Calls[k]
			if !ok {
				ready = false
				continue
			}
			if !c.Involves(q.Session) {
				return result, fmt.Errorf("invocation does not involve this session")
			}
			if old, ok := check.Calls[k]; ok && !c.Covers(old) {
				return result, fmt.Errorf("required invocation changed")
			}
			check.Calls[k] = c
		}
		if ready {
			done, err := d.confirmOnce(ctx, &check)
			if err != nil {
				return result, err
			}
			if done {
				return confirmation{Session: q.Session, Version: check.Version, Calls: q.Calls, SnapshotOnly: q.SnapshotOnly, Confirmed: true}, nil
			}
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-tick.C:
		}
	}
}

func (d *Daemon) confirmOnce(ctx context.Context, check *api.ArchiveCheck) (bool, error) {
	lock := d.uploadLock(check.Session)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Republish late observations without resending unchanged bytes.
	pub, err := d.uploadLocked(ctx, check.Session, check.Version)
	if err != nil {
		return false, err
	}
	check.Version = pub.Meta.Version
	var ok bool
	if err = d.registry("/archive-check", check, &ok); err != nil || !ok {
		return false, err
	}

	if d.objects != nil {
		if _, err := d.readObject(ctx, check.Session, check.Version, false, 90*time.Second); err != nil {
			return false, fmt.Errorf("archive read-back failed: %w", err)
		}
	} else if err := d.confirmHTTP(ctx, check); err != nil {
		return false, err
	}
	_, latest, err := d.prepareUpload(check.Session)
	if err != nil {
		return false, err
	}
	if latest.Version != check.Version {
		return false, fmt.Errorf("session changed during confirmation, stop writers and retry")
	}
	return true, nil
}

func (d *Daemon) confirmHTTP(ctx context.Context, check *api.ArchiveCheck) error {
	// The archive verifies the stored bytes before replying to a conditional GET.
	cfg := d.lib.cfg
	cl := identity.ClientFor(cfg, d.tls, "archive."+cfg.Namespace)
	defer cl.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.Auth.Scheme()+cfg.StoreAddress+api.Files+check.Session+"?version="+check.Version, nil)
	if err != nil {
		return err
	}
	tag := strconv.Quote(check.Version)
	req.Header.Set("If-None-Match", tag)
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified || resp.Header.Get("ETag") != tag {
		return fmt.Errorf("archive read-back failed: %s", resp.Status)
	}
	return nil
}

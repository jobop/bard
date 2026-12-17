package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

type eventLog = api.EventLog

// The SDK transfers a single event. The shared Store owns the durable prefix.
// A one-based, gap-free sequence is also the Store revision, so concurrent
// publishers cannot silently replace each other's events.
func (d *Daemon) appendEvent(ctx context.Context, input Session) (api.Publication, error) {
	var empty api.Publication
	c := d.lib.cfg
	if !c.Publishes() {
		return empty, api.ErrPublishDisabled
	}
	if c.StoreAddress == "" {
		return empty, fmt.Errorf("append requires a Session Store")
	}
	if !api.ValidID(input.ID) || !strings.HasPrefix(input.ID, c.Node+"/") || input.Meta.Revision < 1 || input.Meta.Format != "session-json" || !json.Valid(input.Data) {
		return empty, fmt.Errorf("invalid event source or sequence")
	}
	lock := d.uploadLock(input.ID)
	lock.Lock()
	defer lock.Unlock()
	g, err := d.topology()
	if err != nil || g.Stale || g.MaxSessionUploadBytes < 1 || g.MaxSessionUploadBytes > api.MaxFile {
		return empty, fmt.Errorf("upload policy unavailable")
	}
	var body []byte
	var revision int64
	if input.Meta.Revision > 1 {
		body, revision, err = d.eventPrefix(ctx, input.ID, g.MaxSessionUploadBytes)
		if err != nil {
			return empty, err
		}
	}
	input.Data, err = api.AppendEvent(input.Meta, input.Data, body, revision)
	if err != nil {
		return empty, err
	}
	input.Meta.Count = int(input.Meta.Revision)
	return d.publish(ctx, input, "")
}

// Read the publisher's own head, even if its directory commit was lost.
func (d *Daemon) eventPrefix(parent context.Context, id string, limit int) ([]byte, int64, error) {
	c := d.lib.cfg
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	if d.archiveMethod() == "s3" {
		// This is the publisher's own event log, independent of consumer view filters.
		current, err := d.registryView(id, false)
		if err != nil {
			return nil, 0, err
		}
		if head := current.Sessions[id]; head.S3Blob {
			if !head.Readable || head.Size > limit {
				return nil, 0, fmt.Errorf("denied or oversized S3 event prefix")
			}
			body, err := d.readBlob(ctx, id, head)
			return body, head.Revision, err
		}
	}
	if d.objects != nil {
		data, rev, err := d.objects.EventPrefix(ctx, c.Node, id)
		if len(data) > limit {
			return nil, 0, fmt.Errorf("event log exceeds upload limit")
		}
		return data, rev, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.StoreAuth().Scheme()+c.StoreAddress+api.Files+id, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.storeClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("event prefix unavailable: %s", resp.Status)
	}
	rev, err := strconv.ParseInt(resp.Header.Get("Bard-Event-Revision"), 10, 64)
	if err != nil || rev < 1 {
		return nil, 0, fmt.Errorf("invalid event prefix revision")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(data) > limit || resp.Header.Get("ETag") != strconv.Quote(api.Digest(data)) {
		return nil, 0, fmt.Errorf("invalid or oversized event prefix")
	}
	return data, rev, nil
}

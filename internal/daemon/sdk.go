package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
)

// Session is private to the daemon. Local callers cannot specify addresses,
// credentials, expiry, grants or digests in the publication request.
type Session struct {
	ID   string
	Data []byte
	Meta api.Meta
}

func (d *Daemon) sdk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", 405)
		return
	}
	var in struct {
		discovery.Lifecycle
		Invocation  string       `json:"invocation,omitempty"`
		Session     string       `json:"session,omitempty"`
		Data        []byte       `json:"data,omitempty"`
		Revision    int64        `json:"revision,omitempty"`
		Metadata    api.Metadata `json:"metadata,omitempty"`
		Description string       `json:"description,omitempty"`
	}
	var result any
	var err error
	g, _ := d.topology()
	limit := int64(min(max(g.MaxSessionUploadBytes, 1), api.MaxFile))
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, (limit+2)/3*4+32768))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || (!api.Name.MatchString(in.Alias) && in.Op != "upstream" && in.Op != "fetch") {
		http.Error(w, "invalid or oversized SDK request", 400)
		return
	}
	c := d.lib.cfg
	switch in.Op {
	case "upstream", "fetch":
		if !api.ValidCall(in.Invocation) {
			err = fmt.Errorf("an invocation is required")
			break
		}
		result, err = d.dispatch(api.Query{Op: in.Op, Invocation: in.Invocation, Session: in.Session, UpstreamDisabled: api.BaggageDisablesReads(in.Headers.Get("baggage"))})
	case "snapshot", "append":
		if in.Revision < 1 || in.Revision > 1<<53-1 {
			err = fmt.Errorf("expected positive source revision")
			break
		}
		id := c.Node + "/" + in.Alias
		if _, exists := c.Sessions[in.Alias]; exists || c.AutoPublish[in.Harness].JSONL != nil || strings.HasPrefix(in.Alias, "otel-") {
			err = fmt.Errorf("alias reserved by native source")
			break
		}
		if !json.Valid(in.Data) {
			err = fmt.Errorf("snapshot must be JSON")
			break
		}
		m := api.Meta{Format: "session-json", Harness: in.Harness, Revision: in.Revision, Description: in.Description, Metadata: in.Metadata, Readers: c.SDKReaders}
		if in.Op == "append" {
			result, err = d.appendEvent(r.Context(), Session{ID: id, Data: in.Data, Meta: m})
		} else {
			result, err = d.Publish(r.Context(), Session{ID: id, Data: in.Data, Meta: m})
		}
	case "recover":
		id := d.Discovery.SDKSession(in.Harness, in.Alias)
		q := api.Recovery{Session: id, Harness: in.Harness, Anchor: in.Invocation}
		var rows []api.Observation
		if !q.Valid(c.Node) {
			err = fmt.Errorf("invalid recovery anchor")
		} else if err = d.registry("/sdk/recover", q, &rows); err == nil {
			err = d.Discovery.ImportActivation(q, rows)
			if err == nil {
				err = d.Discovery.Flush()
			}
			result = true
		}
	case "open", "dispatch", "receive", "finish":
		var delivery discovery.Delivery
		delivery, err = d.Discovery.Lifecycle(in.Lifecycle)
		if in.Op == "open" {
			delivery.MaxSessionUploadBytes = g.MaxSessionUploadBytes
		}
		result = delivery
		if err == nil {
			err = d.Discovery.Flush()
		}
	default:
		err = fmt.Errorf("unknown SDK operation")
	}
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	api.Reply(w, result)
}

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

type indexRequest struct{ installed bool }

// Normal probes contain no hashes. A 204 invites one more request for the
// current view. The replica may change between attempts without a cursor.
func (d *Daemon) pullIndex(cl *http.Client, endpoint string, request *indexRequest, g *api.Graph) error {
	path, query, _ := strings.Cut(endpoint, "?")
	probe := query != "since=" && query != ""
	for {
		var prior *api.Manifest
		if !probe {
			prior = d.index.manifest
		}
		body, err := json.Marshal(prior)
		if err != nil {
			return err
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", api.DirectoryMedia)
		// Keep the normal failover budget for a silent registry. Once the
		// transfer starts, allow the same deadline as the streaming handler.
		var first *time.Timer
		if !probe {
			ctx, cancel := context.WithCancel(req.Context())
			defer cancel()
			req = req.WithContext(ctx)
			first = time.AfterFunc(cl.Timeout, cancel)
			cl.Timeout = 5 * time.Minute
		}
		resp, err := cl.Do(req)
		if first != nil {
			first.Stop()
		}
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusNoContent && probe {
			resp.Body.Close()
			probe, endpoint = false, path
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			return &api.HTTPError{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
		}
		if resp.Header.Get("Content-Type") == api.DirectoryMedia {
			if err = d.ingest(resp.Body, prior); err != nil {
				return err
			}
			request.installed = true
			return nil
		}
		// Only a conditional hit can return JSON on the indexed path.
		if !probe {
			return errors.New("expected a streaming directory response")
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
		if err != nil {
			return err
		}
		if len(b) > 4096 || json.Unmarshal(b, g) != nil || !g.Unchanged || g.Version == "" {
			return errors.New("invalid directory probe response")
		}
		return nil
	}
}

package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/jobop/bard/internal/api"
)

// ReadRequest has no bearer credentials, raw evidence or client-supplied roles.
type ReadRequest struct {
	Namespace string       `json:"namespace"`
	Reader    string       `json:"reader"`
	Session   string       `json:"session"`
	Version   string       `json:"version"`
	Revision  int64        `json:"revision"`
	Metadata  api.Metadata `json:"metadata,omitempty"`
}

type Authorizer func(context.Context, ReadRequest) (bool, error)

// HTTPPolicy can narrow a grant on each read, including conditional GETs.
// No redirects, retries, forwarded credentials or authorization cache.
func HTTPPolicy(endpoint string) (Authorizer, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, fmt.Errorf("readPolicyURL requires HTTPS or loopback HTTP without credentials, query or fragment")
	}
	client := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(ctx context.Context, input ReadRequest) (bool, error) {
		raw, err := json.Marshal(input)
		if err != nil {
			return false, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			return true, nil
		case http.StatusUnauthorized, http.StatusForbidden:
			return false, nil
		default:
			return false, fmt.Errorf("unexpected read policy status %d", resp.StatusCode)
		}
	}, nil
}

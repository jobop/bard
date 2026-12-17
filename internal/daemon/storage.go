package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
)

// Only locally configured endpoints can receive credentials. S3 publications
// carry a location fingerprint so an unrelated bucket cannot serve a cache hit.
func configureStorage(c *api.Config) (*archive.Service, error) {
	s := c.Storage
	if s == (api.Storage{}) {
		return nil, nil
	}
	switch s.Type {
	case "embedded":
		store, err := archive.Open(api.Storage{Type: "file", Path: s.Path})
		if err != nil {
			return nil, err
		}
		c.StoreAddress = "embedded"
		return &archive.Service{Auth: c.Auth, Namespace: c.Namespace, Store: store}, nil
	case "http":
		host, port, err := net.SplitHostPort(s.Endpoint)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || portErr != nil || number == 0 || strings.ContainsAny(s.Endpoint, "/@?#") || s != (api.Storage{Type: "http", Endpoint: s.Endpoint}) {
			return nil, errors.New("HTTP storage requires only type and endpoint (host:port)")
		}
		c.StoreAddress = s.Endpoint
		return nil, nil
	case "s3":
		store, err := archive.Open(s)
		if err != nil {
			return nil, fmt.Errorf("daemon S3 storage: %w", err)
		}
		c.StoreAddress = "s3:" + api.Digest([]byte(fmt.Sprintf("%t\x00%s\x00%s", s.Insecure, strings.ToLower(s.Endpoint), s.Bucket)))
		return &archive.Service{Auth: c.Auth, Namespace: c.Namespace, Store: store}, nil
	default:
		return nil, errors.New("daemon storage.type must be http or s3")
	}
}

func (d *Daemon) archiveMethod() string {
	if d.lib.cfg.StoreAddress == "embedded" {
		return "embedded"
	}
	if d.objects != nil {
		return "s3"
	}
	return "http"
}

func (d *Daemon) readObject(parent context.Context, id, version string, cached bool, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	return d.objects.Read(ctx, d.lib.cfg.Node, id, version, cached)
}

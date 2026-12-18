package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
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
	if s.Auth != nil && s.Type != "http" {
		return nil, errors.New("storage.auth requires HTTP storage")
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
		if s != (api.Storage{Type: "http", Endpoint: s.Endpoint, Auth: s.Auth}) {
			return nil, errors.New("unexpected HTTP Store fields")
		}
		endpoint := s.Endpoint
		if !strings.Contains(endpoint, "://") {
			if strings.Contains(endpoint, "/") {
				return nil, errors.New("Store paths require an HTTP(S) URL")
			}
			if s.Auth == nil {
				if _, _, err := net.SplitHostPort(endpoint); err != nil {
					return nil, errors.New("HTTP Store requires a port")
				}
			}
			endpoint = c.StoreAuth().Scheme() + endpoint
		}
		u, err := api.HTTPBase(endpoint)
		if err != nil {
			return nil, err
		}
		if u.Scheme == "http" && !c.StoreAuth().None() && (!net.ParseIP(u.Hostname()).IsLoopback() || s.Auth.CA != "") {
			return nil, errors.New("remote Store credentials require HTTPS")
		}
		c.StoreAddress = u.Host + u.Path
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

func (d *Daemon) readBlob(ctx context.Context, id string, m api.Meta) ([]byte, error) {
	c := d.lib.cfg
	if !api.ValidID(id) || !m.Valid() || !m.S3Blob || m.Address != c.StoreAddress || m.Expired(time.Now().Unix()) {
		return nil, errors.New("invalid S3 blob descriptor")
	}
	const prefix = "bard/none/v2/"
	key := fmt.Sprintf("%s%s/%s/%d-%s.json", prefix, c.Namespace, id, m.Revision, m.Version)
	data, err := d.objects.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if len(data) != m.Size || api.Digest(data) != m.Version {
		return nil, errors.New("corrupt S3 blob")
	}
	return data, nil
}

package provider

import (
	"fmt"
	"path/filepath"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

// Source paths are operator-controlled. A span can only select a native ID.
func ValidateSources(c api.Config) error {
	for _, s := range c.Sessions {
		if err := validateMode(s.Mode, s.Native); err != nil {
			return err
		}
		if !api.ValidDescription(s.Description) {
			return fmt.Errorf("invalid session description")
		}
	}
	if len(c.Sessions) > api.MaxNodeSessions {
		return fmt.Errorf("too many configured sessions")
	}
	for h, p := range c.AutoPublish {
		if err := validateMode(p.Mode, p.Native); err != nil {
			return fmt.Errorf("autoPublish %s: %w", h, err)
		}
		if !api.ValidDescription(p.Description) || (c.OTLPListen == "" && p.JSONL == nil) || !filepath.IsAbs(p.Path) || len(p.Readers) > 512 {
			return fmt.Errorf("invalid autoPublish policy for %s", h)
		}
		if _, ok := p.Adapter(h); !ok {
			return fmt.Errorf("unknown harness %s", h)
		}
		for _, n := range p.Readers {
			if !api.Name.MatchString(n) {
				return fmt.Errorf("invalid reader for %s", h)
			}
		}
	}
	return nil
}

// Match the native layout, then verify the header from the very bytes published.
func Locate(h, id string, p api.Source) (string, error) {
	a, ok := p.Adapter(h)
	if !ok {
		return "", fmt.Errorf("unknown harness %s", h)
	}
	return a.Store.Locate(p.Path, id)
}

func Automatic(h, id, path string, p api.Source) ([]byte, api.Meta, error) {
	s := api.Spec{Metadata: p.Metadata, Description: p.Description, Harness: h, Provider: h, Native: p.Native, Mode: p.Mode, Readers: p.Readers, Path: path}
	a, ok := p.Adapter(h)
	if !ok {
		return nil, api.Meta{}, fmt.Errorf("unknown harness %s", h)
	}
	raw, err := a.Store.Read(p.Path, id, path)
	if err != nil {
		return nil, api.Meta{}, err
	}
	if len(raw) > harness.MaxFile {
		return nil, api.Meta{}, fmt.Errorf("session too large")
	}
	return encodeWith(a, s, raw)
}

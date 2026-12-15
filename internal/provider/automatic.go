package provider

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/google/safeopen"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

// Source paths are operator-controlled. A span can only select a native ID.
func ValidateSources(c api.Config) error {
	for _, s := range c.Sessions {
		if !validMode(s.Mode, s.Native) {
			return fmt.Errorf("invalid session mode or conflicting native setting")
		}
		if !api.ValidDescription(s.Description) {
			return fmt.Errorf("invalid session description")
		}
	}
	if len(c.Sessions) > 128 {
		return fmt.Errorf("too many configured sessions")
	}
	for h, p := range c.AutoPublish {
		if !validMode(p.Mode, p.Native) || !api.ValidDescription(p.Description) || c.OTLPListen == "" || !filepath.IsAbs(p.Path) || len(p.Readers) > 512 || p.AutoArchive && c.Archive == "" {
			return fmt.Errorf("invalid autoPublish policy for %s", h)
		}
		if _, ok := harness.Lookup(h); !ok {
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
	a, ok := harness.Lookup(h)
	if !ok {
		return "", fmt.Errorf("unknown harness %s", h)
	}
	if a.ReadDatabase != nil {
		return p.Path, nil
	}
	var found string
	err := filepath.WalkDir(p.Path, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if !a.Match(path, id) {
			return nil
		}
		if found != "" {
			return fmt.Errorf("ambiguous session file")
		}
		found = path
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fs.ErrNotExist
	}
	return found, nil
}

func Automatic(h, id, path string, p api.Source) ([]byte, api.Meta, error) {
	s := api.Spec{Metadata: p.Metadata, Description: p.Description, Harness: h, Provider: h, Native: p.Native, Mode: p.Mode, Readers: p.Readers, Path: path}
	a, ok := harness.Lookup(h)
	if !ok {
		return nil, api.Meta{}, fmt.Errorf("unknown harness %s", h)
	}
	if a.ReadDatabase != nil {
		if path != p.Path {
			return nil, api.Meta{}, fmt.Errorf("outside approved source")
		}
		raw, err := a.ReadDatabase(path, id)
		if err != nil {
			return nil, api.Meta{}, err
		}
		return encode(s, raw)
	}
	rel, err := filepath.Rel(p.Path, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, api.Meta{}, fmt.Errorf("outside approved directory")
	}
	f, err := safeopen.OpenBeneath(p.Path, rel)
	if err != nil {
		return nil, api.Meta{}, err
	}
	defer f.Close()
	raw, err := readFile(s, f)
	if err != nil {
		return nil, api.Meta{}, err
	}
	if !a.Verify(raw, id) {
		return nil, api.Meta{}, fmt.Errorf("native session ID mismatch")
	}
	return encode(s, raw)
}

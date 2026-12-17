package api

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/jobop/bard/internal/harness"
)

// Keep the legacy provider alias in sync during rolling upgrades.
func normalizeHarness(id, provider *string, version string) error {
	if *id == "" {
		*id = *provider
	}
	if *provider != "" && *provider != *id {
		return errors.New("conflicting harness and provider")
	}
	if _, ok := harness.Lookup(*id); !ok && !harness.External(*id) {
		return errors.New("unsupported session harness")
	}
	if len(version) > 128 {
		return errors.New("harnessVersion exceeds 128 bytes")
	}
	*provider = *id
	return nil
}

func (s *Spec) UnmarshalJSON(data []byte) error {
	type plain Spec
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := normalizeHarness(&v.Harness, &v.Provider, v.HarnessVersion); err != nil {
		return err
	}
	*s = Spec(v)
	return nil
}

func (m *Meta) UnmarshalJSON(data []byte) error {
	type plain Meta
	var v plain
	// Registration previously rejected unknown metadata fields.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	// A trace-only launcher is an unreadable directory entry. It cannot
	// register a provider, claim a body or select a file adapter.
	if v.Harness == ScriptHarness && v.Provider == ScriptHarness && v.Retrieval == "observed" &&
		!v.Readable && v.Version == "" && v.Address == "" &&
		v.Count == 0 && v.Size == 0 && len(v.Readers) == 0 && v.Format == "" && v.HarnessVersion == "" {
		*m = Meta(v)
		return nil
	}
	if err := normalizeHarness(&v.Harness, &v.Provider, v.HarnessVersion); err != nil {
		return err
	}
	*m = Meta(v)
	return nil
}

// Normalize also covers callers that construct a spec directly in Go.
func (s *Spec) Normalize() error {
	return normalizeHarness(&s.Harness, &s.Provider, s.HarnessVersion)
}

// Runtime mappings belong to this daemon, outside the built-in installer.
func (s Source) Adapter(name string) (harness.Adapter, bool) {
	if s.JSONL != nil {
		if s.Native || s.Mode == "native" {
			return harness.Adapter{}, false
		}
		return s.JSONL.Adapter(name)
	}
	return harness.Lookup(name)
}

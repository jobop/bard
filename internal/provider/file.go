package provider

import (
	"encoding/json"
	"fmt"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

func validateMode(mode string, native bool) error {
	if mode == "effective" {
		return fmt.Errorf("effective context requires a live SDK plugin with archiveView=effective, unavailable from file-only sources")
	}
	if mode == "" || mode == "native" || (!native && (mode == "visible" || mode == "evidence")) {
		return nil
	}
	return fmt.Errorf("invalid session mode or conflicting native setting")
}

// Explicit sources keep their previous disclosure scope unless the owner opts in.
func File(s api.Spec) ([]byte, api.Meta, error) {
	if err := s.Normalize(); err != nil {
		return nil, api.Meta{}, err
	}
	raw, e := rawFile(s)
	if e != nil {
		return nil, api.Meta{}, e
	}
	return encode(s, raw)
}

func encode(s api.Spec, raw []byte) ([]byte, api.Meta, error) {
	a, ok := harness.Lookup(s.Provider)
	if !ok {
		return nil, api.Meta{}, fmt.Errorf("unsupported session harness")
	}
	return encodeWith(a, s, raw)
}

func encodeWith(a harness.Adapter, s api.Spec, raw []byte) ([]byte, api.Meta, error) {
	m := api.Meta{Metadata: s.Metadata, Description: s.Description, Harness: s.Provider, HarnessVersion: s.HarnessVersion, Provider: s.Provider, Readers: s.Readers, Format: "visible-json"}
	var data []byte
	if err := validateMode(s.Mode, s.Native); err != nil {
		return nil, m, err
	}
	if s.Mode == "evidence" {
		m.Format = "evidence-json"
	}
	if s.Native || s.Mode == "native" {
		if a.Native == nil {
			return nil, m, fmt.Errorf("native export unsupported")
		}
		m.Format = a.Format
		var err error
		data, m.Count, err = a.Native(raw)
		if err != nil {
			return nil, m, err
		}
	} else {
		rows, e := parseWith(a, s, raw)
		if e != nil {
			return nil, m, e
		}
		data, e = json.Marshal(rows)
		if e != nil {
			return nil, m, e
		}
		m.Count = len(rows)
	}
	m.Size = len(data)
	m.Version = api.Digest(data)
	if !m.Valid() {
		return nil, m, fmt.Errorf("invalid or oversized session")
	}
	return data, m, nil
}

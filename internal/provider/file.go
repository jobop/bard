package provider

import (
	"encoding/json"
	"fmt"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

// File keeps the existing text-only disclosure policy unless the owner opts in.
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
	m := api.Meta{Metadata: s.Metadata, Description: s.Description, Harness: s.Provider, HarnessVersion: s.HarnessVersion, Provider: s.Provider, Readers: s.Readers, Format: "visible-json"}
	var data []byte
	if s.Native {
		a, ok := harness.Lookup(s.Provider)
		if !ok {
			return nil, m, fmt.Errorf("unsupported session harness")
		}
		m.Format = a.Format
		var err error
		data, m.Count, err = a.Native(raw)
		if err != nil {
			return nil, m, err
		}
	} else {
		rows, e := parseRecords(s, raw)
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

package api

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Keep the legacy provider alias in sync during rolling upgrades.
func normalizeHarness(harness, provider *string, version string) error {
	if *harness == "" {
		*harness = *provider
	}
	if *provider != "" && *provider != *harness {
		return errors.New("conflicting harness and provider")
	}
	switch *harness {
	case "dsh", "opencode", "pi":
	default:
		return errors.New("unsupported session harness")
	}
	if len(version) > 128 {
		return errors.New("harnessVersion exceeds 128 bytes")
	}
	*provider = *harness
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

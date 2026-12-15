package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
)

// Metadata travels with the session descriptor, never with the model input.
type Metadata map[string]string

var metadataKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`)

func (m Metadata) Valid() bool {
	if len(m) == 0 {
		return true
	}
	if len(m) > 32 {
		return false
	}
	for k, v := range m {
		if !metadataKey.MatchString(k) || !ValidDescription(v) {
			return false
		}
	}
	raw, err := json.Marshal(m)
	return err == nil && len(raw) <= 2048
}

func (m *Metadata) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return fmt.Errorf("metadata must be a string map")
	}
	var fields map[string]*string
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	out := Metadata{}
	for k, v := range fields {
		if v == nil {
			return fmt.Errorf("metadata values must be strings")
		}
		out[k] = *v
	}
	if !out.Valid() {
		return fmt.Errorf("invalid or oversized session metadata")
	}
	*m = out
	return nil
}

type Plugin struct {
	Name    string          `json:"name"`
	Options json.RawMessage `json:"options,omitempty"`
}

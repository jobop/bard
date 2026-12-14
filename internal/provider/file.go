package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/jobop/bard/internal/api"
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
	m := api.Meta{Description: s.Description, Harness: s.Provider, HarnessVersion: s.HarnessVersion, Provider: s.Provider, Readers: s.Readers, Format: "visible-json"}
	var data []byte
	if s.Native {
		data = raw
		switch s.Provider {
		case "opencode":
			m.Format = "native-json"
			var export struct{ Messages []json.RawMessage }
			if json.Unmarshal(raw, &export) != nil {
				return nil, m, fmt.Errorf("invalid OpenCode export")
			}
			m.Count = len(export.Messages)
		case "dsh", "pi":
			m.Format = "native-jsonl"
			// A trailing record may still be in flight. Preserve every complete line byte for byte.
			start := bytes.LastIndexByte(raw, '\n') + 1
			if len(bytes.TrimSpace(raw[start:])) > 0 && !json.Valid(raw[start:]) {
				data = raw[:start]
			}
			for rest := data; len(rest) > 0; {
				line, tail, _ := bytes.Cut(rest, []byte{10})
				rest = tail
				if len(bytes.TrimSpace(line)) == 0 {
					continue
				}
				if !json.Valid(line) {
					return nil, m, fmt.Errorf("invalid JSONL record")
				}
				m.Count++
			}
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

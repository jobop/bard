package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
)

const MaxFile = 64 << 20

type message struct {
	Role    string
	Content json.RawMessage
}
type block struct {
	Type, Text         string
	Synthetic, Ignored bool
	State              json.RawMessage
}
type emit func(string, string)

func (m message) write(add emit) {
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		add(m.Role, text)
		return
	}
	var parts []block
	if json.Unmarshal(m.Content, &parts) == nil {
		writeParts(m.Role, parts, add)
	}
}

func writeParts(role string, parts []block, add emit) {
	for _, p := range parts {
		if p.Type == "text" && !p.Synthetic && !p.Ignored {
			add(role, p.Text)
		}
	}
}

func lines(raw []byte, fn func([]byte) error) error {
	for {
		row, rest, ok := bytes.Cut(raw, []byte("\n"))
		if !ok {
			if json.Valid(row) {
				return fn(row)
			}
			return nil
		}
		raw = rest
		if len(bytes.TrimSpace(row)) != 0 {
			if e := fn(row); e != nil {
				return e
			}
		}
	}
}

func nativeLines(raw []byte) ([]byte, int, error) {
	data := raw
	count := 0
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
			return nil, 0, fmt.Errorf("invalid JSONL record")
		}
		count++
	}
	return data, count, nil
}

func sessionHeader(raw []byte, id string) bool {
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	var header struct{ Type, ID string }
	return id != "" && json.Unmarshal(line, &header) == nil && header.Type == "session" && header.ID == id
}

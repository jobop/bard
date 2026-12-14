package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/klauspost/compress/zstd"
	"io"
	"os"
	"strings"
)

type message struct {
	Role    string
	Content json.RawMessage
}
type block struct {
	Type, Text         string
	Synthetic, Ignored bool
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
func rawFile(s api.Spec) ([]byte, error) {
	f, e := os.Open(s.Path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return readFile(s, f)
}
func readFile(s api.Spec, f *os.File) ([]byte, error) {
	const max = 64 << 20
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, fmt.Errorf("expected regular file up to 64 MiB")
	}
	var input io.Reader = f
	if s.Provider == "dsh" && strings.HasSuffix(s.Path, ".zstd") {
		z, e := zstd.NewReader(f, zstd.WithDecoderMaxMemory(max), zstd.WithDecoderConcurrency(1))
		if e != nil {
			return nil, e
		}
		defer z.Close()
		input = z
	}
	raw, e := io.ReadAll(io.LimitReader(input, max+1))
	if e != nil {
		return nil, e
	}
	if len(raw) > max {
		return nil, fmt.Errorf("session too large")
	}
	return raw, nil
}
func Load(s api.Spec) ([]api.Record, error) {
	if err := s.Normalize(); err != nil {
		return nil, err
	}
	raw, e := rawFile(s)
	if e != nil {
		return nil, e
	}
	return parseRecords(s, raw)
}
func parseRecords(s api.Spec, raw []byte) ([]api.Record, error) {
	parse := map[string]func([]byte, emit) error{"pi": pi, "dsh": dsh, "opencode": opencode}[s.Provider]
	if parse == nil {
		return nil, fmt.Errorf("invalid provider")
	}
	var records []api.Record
	i := 0
	e := parse(raw, func(role, text string) {
		if role != "user" && role != "assistant" {
			return
		}
		runes := []rune(text)
		for off := 0; off < len(runes); off += 4096 {
			records = append(records, api.Record{Role: role, Text: string(runes[off:min(off+4096, len(runes))]), Index: i, Offset: off})
		}
		i++
	})
	if e != nil {
		return nil, e
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("no visible messages")
	}
	return records, nil
}

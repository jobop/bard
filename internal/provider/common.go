package provider

import (
	"fmt"
	"io"
	"os"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

func rawFile(s api.Spec) ([]byte, error) {
	f, e := os.Open(s.Path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return readFile(s, f)
}

func readFile(s api.Spec, f *os.File) ([]byte, error) {
	const max = api.MaxFile
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, fmt.Errorf("expected regular file up to 64 MiB")
	}
	var input io.Reader = f
	a, ok := harness.Lookup(s.Provider)
	if !ok {
		return nil, fmt.Errorf("unsupported session harness")
	}
	if a.Open != nil {
		r, err := a.Open(s.Path, f)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		input = r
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
	a, ok := harness.Lookup(s.Provider)
	if !ok {
		return nil, fmt.Errorf("invalid provider")
	}
	var records []api.Record
	i := 0
	e := a.Parse(raw, func(role, text string) {
		if s.Mode == "evidence" {
			switch role {
			case "tool", "toolResult":
				role = "tool"
			case "inbox-user":
				role = "user"
			case "user", "assistant":
			default:
				return
			}
			text = filterEvidence(text)
		} else if role != "user" && role != "assistant" {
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

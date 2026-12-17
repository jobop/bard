package provider

import (
	"fmt"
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
	a, ok := harness.Lookup(s.Provider)
	if !ok {
		return nil, fmt.Errorf("unsupported session harness")
	}
	return a.Store.ReadExport(s.Path, f)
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
	return parseWith(a, s, raw)
}

func parseWith(a harness.Adapter, s api.Spec, raw []byte) ([]api.Record, error) {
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

package harness

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

func init() {
	register("pi", Adapter{
		Format: "native-jsonl", Parse: pi, Native: nativeLines, Store: DirectoryStore{Candidates: func(path string) []string {
			base, ok := strings.CutSuffix(filepath.Base(path), ".jsonl")
			if !ok {
				return nil
			}
			ids := []string{base}
			for i, c := range base {
				if c == '_' {
					ids = append(ids, base[i+1:])
				}
			}
			return ids
		}, Verify: sessionHeader,
			Match: func(path, id string) bool {
				name := filepath.Base(path)
				return strings.HasSuffix(name, "_"+id+".jsonl") || name == id+".jsonl"
			}},
	})
}

// Follow the last committed entry to the root. Exclude sibling branches.
func pi(raw []byte, add emit) error {
	type entry struct {
		Type, ID, ParentID string
		Message            message
	}
	entries := map[string]entry{}
	leaf := ""
	err := lines(raw, func(line []byte) error {
		var r entry
		if e := json.Unmarshal(line, &r); e != nil {
			return e
		}
		if r.Type != "session" && r.ID != "" {
			if _, ok := entries[r.ID]; ok {
				return errors.New("duplicate entry")
			}
			entries[r.ID] = r
			leaf = r.ID
		}
		return nil
	})
	if err != nil {
		return err
	}
	var chain []message
	for leaf != "" {
		r, ok := entries[leaf]
		if !ok {
			return errors.New("broken parent chain")
		}
		delete(entries, leaf)
		if r.Type == "message" {
			chain = append(chain, r.Message)
		}
		leaf = r.ParentID
	}
	for i := len(chain) - 1; i >= 0; i-- {
		chain[i].write(add)
	}
	return nil
}

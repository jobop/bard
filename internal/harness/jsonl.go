package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// JSONL is a data-only runtime adapter. Paths are selected by local config,
// never by the carrier. Only explicitly mapped text can leave the source.
type JSONL struct {
	IDField   string `json:"idField"`
	RoleField string `json:"roleField"`
	TextField string `json:"textField"`
}

var fieldName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_-]{0,63}$")

func (j JSONL) Adapter(name string) (Adapter, bool) {
	if !External(name) || j.IDField == j.RoleField || j.IDField == j.TextField || j.RoleField == j.TextField ||
		!fieldName.MatchString(j.IDField) || !fieldName.MatchString(j.RoleField) || !fieldName.MatchString(j.TextField) {
		return Adapter{}, false
	}
	store := DirectoryStore{
		Candidates: func(path string) []string { return []string{strings.TrimSuffix(filepath.Base(path), ".jsonl")} },
		Match:      func(path, id string) bool { return id != "" && filepath.Base(path) == id+".jsonl" },
		Verify: func(raw []byte, id string) bool {
			first, _, _ := bytes.Cut(raw, []byte{10})
			var row map[string]json.RawMessage
			var actual string
			return json.Unmarshal(first, &row) == nil && json.Unmarshal(row[j.IDField], &actual) == nil && actual == id
		},
	}
	return Adapter{Manifest: Manifest{Name: name}, Store: store, Parse: j.parse}, true
}

func (j JSONL) parse(raw []byte, add emit) error {
	var session string
	return lines(raw, func(line []byte) error {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(line, &row); err != nil {
			return err
		}
		if v, ok := row[j.IDField]; ok {
			var id string
			if json.Unmarshal(v, &id) != nil || id == "" || session != "" && id != session {
				return fmt.Errorf("mixed session identifiers")
			}
			session = id
		}
		var role, text string
		if json.Unmarshal(row[j.RoleField], &role) == nil && json.Unmarshal(row[j.TextField], &text) == nil {
			add(role, text)
		}
		return nil
	})
}

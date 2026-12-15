package harness

import (
	"bytes"
	"errors"
	"io"
	"regexp"

	"gopkg.in/yaml.v3"
)

const entry = "- insert:\n    - id: bard-otel\n      name: bard-otel\n"

var emptyList = regexp.MustCompile(`(?m)^[ \t]*\[[ \t]*\][ \t]*`)
var unsafePatch = errors.New("unsupported or conflicting dsh profile, left unchanged")

// Validate the patch as data only. Preserve the user's original YAML and custom tags.
func profile(data []byte) ([]byte, error) {
	var rows []struct {
		ID     string `yaml:"id"`
		Insert []struct {
			ID       string `yaml:"id"`
			Name     string `yaml:"name"`
			Disabled any    `yaml:"disabled"`
		} `yaml:"insert"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&rows); err != nil && err != io.EOF {
		return nil, unsafePatch
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, unsafePatch
	}
	found := false
	for _, row := range rows {
		if row.ID == "bard-otel" {
			return nil, unsafePatch
		}
		for _, p := range row.Insert {
			if p.ID != "bard-otel" && p.Name != "bard-otel" {
				continue
			}
			if found || p.ID != "bard-otel" || p.Name != "bard-otel" || (p.Disabled != nil && p.Disabled != false) {
				return nil, unsafePatch
			}
			found = true
		}
	}
	if found {
		return data, nil
	}
	base := data
	if len(rows) == 0 {
		base = emptyList.ReplaceAll(data, nil)
	}
	next := append([]byte(nil), base...)
	if len(next) > 0 && next[len(next)-1] != '\n' {
		next = append(next, '\n')
	}
	next = append(next, entry...)
	var check []yaml.Node
	if err := yaml.Unmarshal(next, &check); err != nil || len(check) != len(rows)+1 {
		return nil, unsafePatch
	}
	return next, nil
}

package onboard

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/jobop/bard/internal/harness"
	"github.com/jobop/bard/plugins"
)

// Read a fixed allowlist into memory. No archive paths become filesystem paths.
func assets() (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(plugins.Bundle))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	out := map[string][]byte{}
	wanted := map[string]bool{"SKILL.md": true, "package.json": true}
	for _, name := range harness.Names() {
		wanted[name+".js"] = true
	}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(header.Name, "package/")
		if wanted[name] {
			data, err := io.ReadAll(reader)
			if err != nil {
				return nil, err
			}
			if out[name] != nil || header.Typeflag != tar.TypeReg || len(data) == 0 {
				return nil, fmt.Errorf("invalid bundled asset %s", name)
			}
			out[name] = data
		}
	}
	if len(out) != len(wanted) {
		return nil, fmt.Errorf("incomplete plugin bundle")
	}
	// Keep the profile manifest identical to the one written by bard-setup.
	var pkg struct {
		Name    string            `json:"name"`
		Version string            `json:"version"`
		Type    string            `json:"type"`
		Main    string            `json:"main"`
		Engines map[string]string `json:"engines"`
	}
	if err := json.Unmarshal(out["package.json"], &pkg); err != nil {
		return nil, err
	}
	delete(pkg.Engines, "node")
	out["package.json"], err = json.Marshal(pkg)
	return out, err
}

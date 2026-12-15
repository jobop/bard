package onboard

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strings"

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
		switch name {
		case "pi.js", "opencode.js", "dsh.js", "SKILL.md", "package.json":
			data, err := io.ReadAll(reader)
			if err != nil {
				return nil, err
			}
			if header.Typeflag != tar.TypeReg || len(data) == 0 {
				return nil, fmt.Errorf("invalid bundled asset %s", name)
			}
			out[name] = data
		}
	}
	if len(out) != 5 {
		return nil, fmt.Errorf("incomplete plugin bundle")
	}
	// Keep the profile manifest identical to the one written by bard-setup.
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Type    string `json:"type"`
		Main    string `json:"main"`
		Engines struct {
			DSH string `json:"dsh"`
		} `json:"engines"`
	}
	if err := json.Unmarshal(out["package.json"], &pkg); err != nil {
		return nil, err
	}
	out["package.json"], err = json.Marshal(pkg)
	return out, err
}

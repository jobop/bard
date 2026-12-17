// Package localfs handles the OS-specific filesystem guarantees used by Bard.
package localfs

import (
	"net/url"
	"path/filepath"
)

// SQLiteURL preserves drive letters and escapes special characters in filenames.
func SQLiteURL(path string) url.URL {
	p := filepath.ToSlash(path)
	if vol := filepath.VolumeName(path); len(vol) == 2 && vol[1] == ':' {
		p = "/" + p
	}
	return url.URL{Scheme: "file", Path: p}
}

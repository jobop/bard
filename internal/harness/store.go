package harness

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/safeopen"
)

// SessionStore is the read-only boundary between a native store and publication.
// Only operator configuration can select the root. IDs come from untrusted spans.
type SessionStore interface {
	Validate() error
	Locate(root, id string) (string, error)
	Read(root, id, path string) ([]byte, error)
	Sidecar(path string) string
	ReadExport(path string, file *os.File) ([]byte, error)
}

// BatchLocator is optional. Existing stores can keep resolving one ID at a time.
type BatchLocator interface {
	LocateMany(root string, ids []string) map[string]string
}

type DirectoryStore struct {
	// Candidates extracts possible native IDs from a file name. Match and
	// Verify remain authoritative for both individual and batch reads.
	Candidates func(path string) []string
	Match      func(path, id string) bool
	Verify     func(raw []byte, id string) bool
	Decode     func(path string, r io.Reader) (io.ReadCloser, error)
}

func (s DirectoryStore) Validate() error {
	if s.Match == nil || s.Verify == nil {
		return fmt.Errorf("directory store requires match and identity check")
	}
	return nil
}

func (DirectoryStore) Sidecar(string) string { return "" }

func (s DirectoryStore) Locate(root, id string) (string, error) {
	var found string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !s.Match(path, id) {
			return nil
		}
		if found != "" {
			return fmt.Errorf("ambiguous session file")
		}
		found = path
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fs.ErrNotExist
	}
	return found, nil
}

func (s DirectoryStore) LocateMany(root string, ids []string) map[string]string {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		candidates := ids
		if s.Candidates != nil {
			candidates = s.Candidates(path)
		}
		for _, id := range candidates {
			if !wanted[id] || !s.Match(path, id) {
				continue
			}
			if prev, ok := found[id]; ok && prev != path {
				found[id] = ""
			} else {
				found[id] = path
			}
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return found
}

func (s DirectoryStore) Read(root, id, path string) ([]byte, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || !s.Match(path, id) {
		return nil, fmt.Errorf("outside approved session path")
	}
	f, err := safeopen.OpenBeneath(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := s.ReadExport(path, f)
	if err != nil {
		return nil, err
	}
	if !s.Verify(raw, id) {
		return nil, fmt.Errorf("native session ID mismatch")
	}
	return raw, nil
}

type DatabaseStore struct {
	Query   func(path, id string) ([]byte, error)
	Journal func(path string) string
}

func (s DatabaseStore) Validate() error {
	if s.Query == nil {
		return fmt.Errorf("database store requires a read-only query")
	}
	return nil
}

func (DatabaseStore) Locate(root, id string) (string, error) { return root, nil }

func (s DatabaseStore) Read(root, id, path string) ([]byte, error) {
	if root != path {
		return nil, fmt.Errorf("outside approved source")
	}
	return s.Query(path, id)
}

func (s DatabaseStore) Sidecar(path string) string {
	if s.Journal != nil {
		return s.Journal(path)
	}
	return ""
}

// Explicit session files can be exports of a database-backed harness.
func (DatabaseStore) ReadExport(path string, f *os.File) ([]byte, error) {
	return readExport(path, f, nil)
}

func (s DirectoryStore) ReadExport(path string, f *os.File) ([]byte, error) {
	return readExport(path, f, s.Decode)
}

func readExport(path string, f *os.File, decode func(string, io.Reader) (io.ReadCloser, error)) ([]byte, error) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return nil, fmt.Errorf("expected regular file up to 64 MiB")
	}
	var r io.Reader = f
	if decode != nil {
		decoded, err := decode(path, f)
		if err != nil {
			return nil, err
		}
		defer decoded.Close()
		r = decoded
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxFile {
		return nil, fmt.Errorf("session too large")
	}
	return raw, nil
}

package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jobop/bard/internal/harness"
)

const Files = "/v2/sessions/"
const MaxFile = harness.MaxFile

var Version = regexp.MustCompile("^[a-f0-9]{64}$")

type Publication struct {
	Evidence []Observation `json:"evidence,omitempty"`
	Session  string        `json:"session"`
	Meta     Meta          `json:"meta"`
}

func ValidDescription(s string) bool {
	return utf8.ValidString(s) && len(s) <= 256 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (m Meta) Valid() bool {
	if m.S3Blob && (m.Retrieval != "s3" || m.Format != "session-json" || m.Revision < 1 || m.Revision > 1<<53-1) {
		return false
	}
	if m.Revision < 0 || !ValidDescription(m.Description) || !m.Metadata.Valid() {
		return false
	}
	if normalizeHarness(&m.Harness, &m.Provider, m.HarnessVersion) != nil {
		return false
	}
	if !Version.MatchString(m.Version) || m.Count < 1 || len(m.Readers) > 512 || m.Size < 0 || m.Size > MaxFile {
		return false
	}
	for _, n := range m.Readers {
		if !Name.MatchString(n) {
			return false
		}
	}
	a, _ := harness.Lookup(m.Harness)
	return m.Format == "" || m.Format == "session-json" || m.Format == "visible-json" || m.Format == "evidence-json" || m.Format == a.Format
}

// SendFile must only be called after authorizing the requesting node.
func SendFile(w http.ResponseWriter, r *http.Request, m Meta, data []byte) {
	if v := r.URL.Query().Get("version"); v != "" && v != m.Version {
		http.Error(w, "stale version", 409)
		return
	}
	tag := strconv.Quote(m.Version)
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(304)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

// A positive source revision identifies exactly one body, including on retry.
func (m Meta) ConflictsWith(old Meta) bool {
	return old.Revision > m.Revision || m.Revision > 0 && old.Revision == m.Revision && old.Version != m.Version
}

// StoreReceipt identifies the snapshot actually committed, even on a retry.
type StoreReceipt struct {
	Version   string `json:"version"`
	Revision  int64  `json:"revision"`
	StartedAt int64  `json:"started_at"`
	ExpiresAt int64  `json:"expires_at"`
}

func (m Meta) StoreReceipt() StoreReceipt {
	return StoreReceipt{Version: m.Version, Revision: m.Revision, StartedAt: m.StartedAt, ExpiresAt: m.ExpiresAt}
}

type StoreBase struct {
	Revision int64
	Version  string
}

// StoreConflict requires an atomic compare before replacing an unexpired row.
// Matching SDK revisions are examined by the service without rewriting the row.
// Native files can participate in a new invocation without changing their mtime.
func (m Meta) StoreConflict(old Meta) bool {
	if b := m.StoreBase; b != nil && (b.Version != old.Version || b.Revision != old.Revision) {
		return true
	}
	return m.ConflictsWith(old) || (m.Format == "session-json" && m.Revision > 0 && m.Revision == old.Revision)
}

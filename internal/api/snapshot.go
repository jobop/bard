package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const Files = "/v2/sessions/"
const MaxFile = 64 << 20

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
	if !ValidDescription(m.Description) {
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
	switch m.Format {
	case "", "visible-json":
	case "native-json":
		if m.Provider != "opencode" {
			return false
		}
	case "native-jsonl":
		if m.Provider == "opencode" {
			return false
		}
	default:
		return false
	}
	return true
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

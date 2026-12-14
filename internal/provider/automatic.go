package provider

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/safeopen"
	"github.com/jobop/bard/internal/api"
	_ "modernc.org/sqlite"
)

// Source paths are operator-controlled. A span can only select a native ID.
func ValidateSources(c api.Config) error {
	for _, s := range c.Sessions {
		if !api.ValidDescription(s.Description) {
			return fmt.Errorf("invalid session description")
		}
	}
	if len(c.Sessions) > 128 {
		return fmt.Errorf("too many configured sessions")
	}
	for h, p := range c.AutoPublish {
		if !api.ValidDescription(p.Description) || c.OTLPListen == "" || !filepath.IsAbs(p.Path) || len(p.Readers) > 512 || p.AutoArchive && c.Archive == "" {
			return fmt.Errorf("invalid autoPublish policy for %s", h)
		}
		switch h {
		case "opencode", "pi", "dsh":
		default:
			return fmt.Errorf("unknown harness %s", h)
		}
		for _, n := range p.Readers {
			if !api.Name.MatchString(n) {
				return fmt.Errorf("invalid reader for %s", h)
			}
		}
	}
	return nil
}

// Match the native layout, then verify the header from the very bytes published.
func Locate(h, id string, p api.Source) (string, error) {
	if h == "opencode" {
		return p.Path, nil
	}
	var found string
	err := filepath.WalkDir(p.Path, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		name := d.Name()
		match := h == "pi" && (strings.HasSuffix(name, "_"+id+".jsonl") || name == id+".jsonl") ||
			h == "dsh" && filepath.Base(filepath.Dir(path)) == id && strings.HasPrefix(name, "session.") && (strings.HasSuffix(name, ".jsonl.zstd") || strings.HasSuffix(name, ".jsonl"))
		if !match {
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

func Automatic(h, id, path string, p api.Source) ([]byte, api.Meta, error) {
	s := api.Spec{Description: p.Description, Harness: h, Provider: h, Native: p.Native, Readers: p.Readers, Path: path}
	if h == "opencode" {
		raw, err := readSQLite(path, id)
		if err != nil {
			return nil, api.Meta{}, err
		}
		return encode(s, raw)
	}
	rel, err := filepath.Rel(p.Path, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, api.Meta{}, fmt.Errorf("outside approved directory")
	}
	f, err := safeopen.OpenBeneath(p.Path, rel)
	if err != nil {
		return nil, api.Meta{}, err
	}
	defer f.Close()
	raw, err := readFile(s, f)
	if err != nil {
		return nil, api.Meta{}, err
	}
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	var header struct{ Type, ID string }
	if json.Unmarshal(line, &header) != nil || header.Type != "session" || header.ID != id {
		return nil, api.Meta{}, fmt.Errorf("native session ID mismatch")
	}
	return encode(s, raw)
}

// Read only this session's messages and parts, using one consistent SQLite statement.
func readSQLite(path, id string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected OpenCode database")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT m.id,m.data,p.id,p.data
 FROM message m JOIN session s ON s.id=m.session_id
 LEFT JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
 WHERE m.session_id=? ORDER BY m.time_created,m.id,p.time_created,p.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type messageRow struct {
		Info  json.RawMessage   `json:"info"`
		Parts []json.RawMessage `json:"parts"`
	}
	var messages []messageRow
	last := ""
	size := 0
	for rows.Next() {
		var mid string
		var data, part []byte
		var pid sql.NullString
		if err = rows.Scan(&mid, &data, &pid, &part); err != nil {
			return nil, err
		}
		if mid != last || len(messages) == 0 {
			last = mid
			size += len(data)
			messages = append(messages, messageRow{Info: data})
		}
		if pid.Valid {
			size += len(part)
			m := &messages[len(messages)-1]
			m.Parts = append(m.Parts, part)
		}
		if size > api.MaxFile {
			return nil, fmt.Errorf("session too large")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fs.ErrNotExist
	}
	return json.Marshal(map[string]any{"id": id, "messages": messages})
}

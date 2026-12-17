package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/jobop/bard/internal/localfs"
	_ "modernc.org/sqlite"
)

func init() {
	register("opencode", Adapter{
		Format: "native-json", Parse: opencode, Native: nativeExport,
		Store: DatabaseStore{Query: readSQLite,
			Journal: func(path string) string { return path + "-wal" }},
	})
}

func nativeExport(raw []byte) ([]byte, int, error) {
	var export struct{ Messages []json.RawMessage }
	if json.Unmarshal(raw, &export) != nil {
		return nil, 0, fmt.Errorf("invalid OpenCode export")
	}
	return raw, len(export.Messages), nil
}

func opencode(raw []byte, add emit) error {
	var export struct {
		Messages []struct {
			Info  struct{ Role string }
			Parts []block
		}
	}
	if e := json.Unmarshal(raw, &export); e != nil {
		return e
	}
	for _, m := range export.Messages {
		for _, p := range m.Parts {
			if p.Type != "tool" {
				writeParts(m.Info.Role, []block{p}, add)
				continue
			}
			if p.Synthetic || p.Ignored || m.Info.Role != "assistant" {
				continue
			}
			var state struct{ Status, Output string }
			if json.Unmarshal(p.State, &state) == nil && state.Status == "completed" && state.Output != "" {
				add("tool", state.Output)
			}
		}
	}
	return nil
}

// Read only this session's messages and parts, using one consistent SQLite statement.
func readSQLite(path, id string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected OpenCode database")
	}
	u := localfs.SQLiteURL(path)
	u.RawQuery = "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)"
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
		if size > MaxFile {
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

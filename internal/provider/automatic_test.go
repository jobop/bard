package provider

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestApprovedFiles(t *testing.T) {
	for _, h := range []string{"dsh", "pi"} {
		t.Run(h, func(t *testing.T) {
			p := api.Source{Path: t.TempDir(), Native: true, Readers: []string{"bob"}}
			name := filepath.Join(p.Path, "time_abc.jsonl")
			if h == "dsh" {
				name = filepath.Join(p.Path, "abc", "session.v4.jsonl")
			}
			if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
				t.Fatal(err)
			}
			write := func(name, id string) {
				t.Helper()
				if err := os.WriteFile(name, []byte(`{"type":"session","id":"`+id+`"}`+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(name, "abc")
			path, err := Locate(h, "abc", p)
			if err != nil || path != name {
				t.Fatal(path, err)
			}
			_, m, err := Automatic(h, "abc", path, p)
			if err != nil || m.Harness != h || m.Readers[0] != "bob" {
				t.Fatal(m, err)
			}
			write(name, "wrong")
			if _, _, e := Automatic(h, "abc", path, p); e == nil {
				t.Fatal("accepted a different session")
			}
			outside := filepath.Join(t.TempDir(), "private")
			write(outside, "abc")
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, name); err != nil {
				t.Fatal(err)
			}
			if _, _, e := Automatic(h, "abc", path, p); e == nil {
				t.Fatal("followed symlink outside policy")
			}
		})
	}
}
func TestOpenCodeSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
 CREATE TABLE session(id TEXT);
 CREATE TABLE message(id TEXT,session_id TEXT,time_created INTEGER,data TEXT);
 CREATE TABLE part(id TEXT,session_id TEXT,message_id TEXT,time_created INTEGER,data TEXT);
 INSERT INTO session VALUES('a'),('b');
 INSERT INTO message VALUES('m','a',1,'{"role":"assistant"}');
 INSERT INTO part VALUES('p','a','m',1,'{"type":"text","text":"approved"}'),('q','b','m',1,'{"type":"text","text":"foreign"}'),('r','a','m',2,'{"type":"tool","text":"hidden"}');`)
	if err != nil {
		t.Fatal(err)
	}
	for _, native := range []bool{true, false} {
		data, _, err := Automatic("opencode", "a", path, api.Source{Path: path, Native: native})
		if err != nil || !strings.Contains(string(data), "approved") || strings.Contains(string(data), "foreign") || strings.Contains(string(data), "hidden") != native {
			t.Fatal(string(data), err)
		}
	}
}
